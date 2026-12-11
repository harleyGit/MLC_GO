-- 补齐商品发布、类目模板与属性能力的运维错误字典；运行时仍使用 Go 业务码。
INSERT INTO hg_error_code_catalog (code,error_key,module,submodule,http_status,default_message,retryable) VALUES
(1401004,'MALL_CATEGORY_TEMPLATE_CHANGED','MALL',1,409,'类目模板已更新，请重新加载后核对商品属性',false),
(1401005,'MALL_CATEGORY_TEMPLATE_INVALID','MALL',1,400,'类目模板或商品类型无效',false),
(1401006,'MALL_ATTRIBUTE_REQUIRED','MALL',1,400,'请填写必填属性并选择必填销售规格',false),
(1401007,'MALL_ATTRIBUTE_VALUE_INVALID','MALL',1,400,'属性或销售规格不符合类目模板',false),
(1401008,'MALL_CATEGORY_NOT_ALLOWED','MALL',1,403,'请选择当前店铺可经营的叶子类目',false),
(1401009,'MALL_SKU_COMBINATION_DUPLICATE','MALL',1,409,'SKU 规格组合重复',false),
(1401010,'MALL_SKU_LIMIT_EXCEEDED','MALL',1,400,'商品最多支持 5 个销售规格维度、500 个 SKU',false),
(1401011,'MALL_MEMBERSHIP_PLAN_INVALID','MALL',1,400,'请选择本店有效的会员权益方案及版本',false),
(1401012,'MALL_ATTRIBUTE_SKU_IN_USE','MALL',1,409,'当前类目模板仍将该属性用作销售规格，请先更新引用模板',false);
