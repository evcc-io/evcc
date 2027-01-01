CREATE TABLE `settings` (
    `key` text
  , `value` text
  , PRIMARY KEY(`key`)
);

-- priority at the buffer, so raising the priority raises the buffer
INSERT INTO `settings`(key, value) VALUES ('prioritySoc', '50');
INSERT INTO `settings`(key, value) VALUES ('bufferSoc', '50');
INSERT INTO `settings`(key, value) VALUES ('bufferStartSoc', '60');
