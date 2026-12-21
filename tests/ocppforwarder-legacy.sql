BEGIN;

CREATE TABLE `settings` (
    `key` text
  , `value` text
  , PRIMARY KEY(`key`)
);

INSERT INTO settings("key", value) VALUES('ocppforwarder', '[{"stationId":"legacy-readonly","upstreamUrl":"ws://localhost:1/ocpp","readOnly":true},{"stationId":"legacy-control","upstreamUrl":"ws://localhost:2/ocpp"}]');

COMMIT;
