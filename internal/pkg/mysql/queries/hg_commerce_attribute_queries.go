/*
 * @Author: GangHuang harleysor@qq.com
 * @Date: 2026-12-05 15:19:07
 * @LastEditors: GangHuang harleysor@qq.com
 * @LastEditTime: 2026-12-05 16:14:57
 * @FilePath: /MLC_GO/internal/pkg/mysql/queries/hg_commerce_attribute_queries.go
 * @Description: 这是默认设置,请设置`customMade`, 打开koroFileHeader查看配置 进行设置: https://github.com/OBKoro1/koro1FileHeader/wiki/%E9%85%8D%E7%BD%AE
 */
package SQLQueriesPackage

const (
	// 管理字典按唯一 code 正序；最多 21 项、无 COUNT 或深 offset，名称只做字面前缀，提示限定查询预算。
	hgCommerceLibraryColumns = `a.attribute_id,a.code,a.name,a.group_code,a.data_type,a.unit_dimension,a.default_unit,a.description,a.default_values,a.enabled,a.version,a.sku_capable,a.filter_capable,a.value_policy`
	// SELECT /*+ MAX_EXECUTION_TIME(500) */ 这是 MySQL 的优化器提示（Optimizer Hint）。限制这条 SELECT 查询的执行时间为 500 毫秒。如果执行超时，MySQL 会尝试中止查询并返回错误。目的： 防止慢 SQL 长时间占用数据库资源
	HGCommerceLibraryPageSQL = `SELECT /*+ MAX_EXECUTION_TIME(500) */ ` + hgCommerceLibraryColumns + `,
		(SELECT COUNT(*) FROM commerce_attribute_option o WHERE o.attribute_id=a.attribute_id AND o.enabled=1),
		(SELECT COUNT(*) FROM (SELECT DISTINCT u.category_id FROM commerce_template_attribute_usage u
			JOIN commerce_category c ON c.id=u.category_id AND c.status=1
			WHERE u.attribute_id=a.attribute_id ORDER BY u.category_id LIMIT 101) refs)
		FROM commerce_attribute a WHERE a.code>? AND (?=0 OR a.enabled=1)
		AND (?='' OR (?=1 AND a.code LIKE ? ESCAPE '!') OR a.name LIKE ? ESCAPE '!')
		AND (?='' OR a.group_code=?) AND (?='' OR a.data_type=?) AND (?=0 OR a.enabled=0) ORDER BY a.code LIMIT 21`
	HGCommerceLibraryGetSQL      = `SELECT ` + hgCommerceLibraryColumns + ` FROM commerce_attribute a WHERE a.attribute_id=?`
	HGCommerceLibraryLockSQL     = HGCommerceLibraryGetSQL + ` FOR UPDATE`
	HGCommerceLibraryCodeLockSQL = `SELECT ` + hgCommerceLibraryColumns + ` FROM commerce_attribute a WHERE a.code=? FOR UPDATE`
	// 根据商品属性 ID，查询该属性下的所有选项（最多 51 条），并按照指定顺序排列
	// ORDER BY sort_order, option_id	优先按照排序权重升序排列，权重相同时按照选项 ID 升序排列
	// LIMIT 51	最多查询 51 条数据
	HGCommerceLibraryOptionsSQL = `SELECT option_id,label,hex_color,enabled FROM commerce_attribute_option WHERE attribute_id=?
		ORDER BY sort_order,option_id LIMIT 51`
	HGCommerceLibraryGroupsSQL      = `SELECT group_code,name FROM commerce_attribute_group ORDER BY sort_order,group_code LIMIT 50`
	HGCommerceLibraryGroupExistsSQL = `SELECT EXISTS(SELECT 1 FROM commerce_attribute_group WHERE group_code=?)`
	// 字典按唯一编码或主键写入，值策略与标准值及版本于同一事务保存。
	HGCommerceLibraryInsertSQL = `INSERT INTO commerce_attribute(attribute_id,code,name,group_code,data_type,unit_dimension,default_unit,description,default_values,enabled,sku_capable,filter_capable,value_policy)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`
	HGCommerceLibraryUpdateSQL = `UPDATE commerce_attribute SET name=?,group_code=?,default_unit=?,description=?,default_values=?,enabled=?,sku_capable=?,filter_capable=?,value_policy=?,version=version+1
		WHERE attribute_id=? AND version=?`
	HGCommerceLibraryDisableSQL = `UPDATE commerce_attribute SET enabled=0,version=version+1 WHERE attribute_id=? AND version=? AND enabled=1`
	// 持有属性行锁，选项仅能通过同一字典写入口更新；最多 50 项。未提交的旧选项保留标识并置停用。
	HGCommerceLibraryOptionsSaveSQL = `INSERT INTO commerce_attribute_option(attribute_id,option_id,label,hex_color,enabled,sort_order)
		SELECT ?,src.option_id,src.label,src.hex_color,src.enabled,src.position-1 FROM JSON_TABLE(?, '$[*]' COLUMNS(
			position FOR ORDINALITY,option_id VARCHAR(32) PATH '$.id',label VARCHAR(64) PATH '$.label',
			hex_color VARCHAR(7) PATH '$.hex',enabled TINYINT PATH '$.enabled')) src
		ON DUPLICATE KEY UPDATE label=src.label,hex_color=src.hex_color,enabled=src.enabled,sort_order=src.position-1`
	// 直接引用按 attribute_id 前缀分组分页；最多返回 101 个类目，附带独立的销售规格标记。
	HGCommerceLibraryReferencesSQL = `SELECT /*+ MAX_EXECUTION_TIME(500) */ u.category_id,c.name,MAX(u.is_sale)
		FROM commerce_template_attribute_usage u JOIN commerce_category c ON c.id=u.category_id AND c.status=1
		WHERE u.attribute_id=? AND u.category_id>? GROUP BY u.category_id,c.name ORDER BY u.category_id LIMIT 101`
	// 属性行锁内用索引点查；模板写入先对字典行取共享锁，再更新引用。
	HGCommerceLibrarySKUInUseSQL = `SELECT /*+ MAX_EXECUTION_TIME(500) */ EXISTS(SELECT 1 FROM commerce_template_attribute_usage u
		JOIN commerce_category c ON c.id=u.category_id AND c.status=1 WHERE u.attribute_id=? AND u.is_sale=1)`
)
