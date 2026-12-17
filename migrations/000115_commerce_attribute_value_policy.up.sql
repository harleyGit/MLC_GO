ALTER TABLE commerce_attribute
    ADD COLUMN value_policy JSON NULL COMMENT '字典允许的属性值模式及能力上限；NULL 保留历史模板协议',
    ALGORITHM=INSTANT;
