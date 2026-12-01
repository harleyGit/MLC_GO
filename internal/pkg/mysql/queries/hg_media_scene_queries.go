package SQLQueriesPackage

const (
	hgMediaSceneFields = `purpose,module,name,bucket,object_prefix,allowed_mimes,max_size,visibility,replaceable,multipart,require_audit,delete_grace_seconds,enabled,config_version`
	// 管理列表按不变的 purpose 正向游标，条件分别使用存活索引及模块索引；最多返回 limit+1 行。
	HGMediaSceneListSQL       = `SELECT ` + hgMediaSceneFields + ` FROM media_scenes WHERE deleted_at IS NULL AND purpose>? AND purpose>=? AND purpose<? ORDER BY purpose LIMIT ?`
	HGMediaSceneModuleListSQL = `SELECT ` + hgMediaSceneFields + ` FROM media_scenes WHERE module=? AND deleted_at IS NULL AND purpose>? AND purpose>=? AND purpose<? ORDER BY purpose LIMIT ?`
	// 客户端只读启用场景的公开字段，上传校验同样使用主键点查，不回退至已停用的静态配置。
	HGMediaSceneOptionsSQL       = `SELECT purpose,name,module,allowed_mimes,max_size,replaceable,enabled FROM media_scenes WHERE enabled=TRUE AND deleted_at IS NULL AND purpose>? ORDER BY purpose LIMIT ?`
	HGMediaSceneModuleOptionsSQL = `SELECT purpose,name,module,allowed_mimes,max_size,replaceable,enabled FROM media_scenes WHERE module=? AND enabled=TRUE AND deleted_at IS NULL AND purpose>? ORDER BY purpose LIMIT ?`
	HGMediaSceneGetSQL           = `SELECT ` + hgMediaSceneFields + ` FROM media_scenes WHERE purpose=? AND deleted_at IS NULL`
	HGMediaSceneUploadSQL        = `SELECT allowed_mimes,max_size FROM media_scenes WHERE purpose=? AND enabled=TRUE AND deleted_at IS NULL`
	// 单场景主键写入、版本 CAS 及审计同一短事务；逻辑删除不释放已用编码或级联媒体。
	HGMediaSceneCreateSQL = `INSERT INTO media_scenes (purpose,module,name,bucket,object_prefix,allowed_mimes,max_size,enabled) VALUES (?,?,?,'mlc-temp',?,?,?,?)`
	HGMediaSceneUpdateSQL = `UPDATE media_scenes SET name=?,allowed_mimes=?,max_size=?,enabled=?,config_version=config_version+1 WHERE purpose=? AND config_version=? AND deleted_at IS NULL`
	HGMediaSceneDeleteSQL = `UPDATE media_scenes SET enabled=FALSE,deleted_at=NOW(3),config_version=config_version+1 WHERE purpose=? AND config_version=? AND deleted_at IS NULL`
)
