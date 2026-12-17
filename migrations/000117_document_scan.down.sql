-- 先停止接入与 Worker，在隔离环境确认无对象和有效任务，再依次移除扫描专用表。
DROP TABLE scan_job_inputs;
DROP TABLE scan_jobs;
DROP TABLE scan_inputs;
DROP TABLE scan_cleanup;
