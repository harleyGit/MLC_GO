DROP TABLE scan_daily_quota;
DROP TABLE scan_workers;
ALTER TABLE scan_inputs MODIFY COLUMN state VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL
    COMMENT 'ready、deleting 或 deleted；已撤销时禁止读取';
