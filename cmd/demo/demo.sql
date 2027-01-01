-- the demo installation: devices, loadpoints, tariffs and settings. Scripts call demo.js and the Go model (demo.*)

-- pv meters
INSERT INTO configs (id, class, type, title, icon, value) VALUES
  (1, 2, 'custom', 'South roof', '', '{"power":{"source":"js","vm":"shared","script":"demo.pv(0)"}}'),
  (2, 2, 'custom', 'Garage roof', '', '{"power":{"source":"js","vm":"shared","script":"demo.pv(1)"}}'),
  (3, 2, 'custom', 'Balcony', '', '{"power":{"source":"js","vm":"shared","script":"demo.pv(2)"}}');

-- battery, capacity as in history.go
INSERT INTO configs (id, class, type, title, icon, value) VALUES
  (4, 2, 'custom', 'Basement', '', '{"power":{"source":"js","vm":"shared","script":"state.batterypower"},"soc":{"source":"js","vm":"shared","script":"state.batterySoc"},"capacity":25,"batterymodes":["normal","holddischarge","charge"],"batterymode":{"source":"js","vm":"shared","script":"state.batteryMode = batteryMode"}}');

-- consumer meters
INSERT INTO configs (id, class, type, title, icon, value) VALUES
  (5, 2, 'custom', 'Fridge', 'cooler', '{"power":{"source":"js","vm":"shared","script":"demo.consumer(0)"}}'),
  (6, 2, 'custom', 'Dishwasher', 'dishwasher', '{"power":{"source":"js","vm":"shared","script":"demo.consumer(1)"}}'),
  (7, 2, 'custom', 'Washing machine', 'laundry', '{"power":{"source":"js","vm":"shared","script":"demo.consumer(2)"}}'),
  (8, 2, 'custom', 'Dryer', 'dryer', '{"power":{"source":"js","vm":"shared","script":"demo.consumer(3)"}}'),
  (9, 2, 'custom', 'E-bike', 'bike', '{"power":{"source":"js","vm":"shared","script":"demo.consumer(4)"}}');

-- grid and charger meters
INSERT INTO configs (id, class, type, title, icon, value) VALUES
  (10, 2, 'custom', '', '', '{"power":{"source":"js","vm":"shared","script":"gridPower()"}}'),
  (11, 2, 'custom', '', '', '{"power":{"source":"js","vm":"shared","script":"chargePower(0)"}}'),
  (12, 2, 'custom', '', '', '{"power":{"source":"js","vm":"shared","script":"chargePower(1)"}}');

-- chargers: carport, garage, heat pump
INSERT INTO configs (id, class, type, title, icon, value) VALUES
  (13, 1, 'custom', '', '', '{"enable":{"source":"js","vm":"shared","script":"state.loadpoints[0].enabled = enable"},"enabled":{"source":"js","vm":"shared","script":"state.loadpoints[0].enabled"},"status":{"source":"js","vm":"shared","script":"chargerStatus(0)"},"maxcurrent":{"source":"js","vm":"shared","script":"state.loadpoints[0].maxcurrent = maxcurrent"},"phases1p3p":{"source":"js","vm":"shared","script":"state.loadpoints[0].phases = phases === 1 ? 1 : 3"},"tos":true}'),
  (14, 1, 'custom', '', '', '{"enable":{"source":"js","vm":"shared","script":"state.loadpoints[1].enabled = enable"},"enabled":{"source":"js","vm":"shared","script":"state.loadpoints[1].enabled"},"status":{"source":"js","vm":"shared","script":"chargerStatus(1)"},"maxcurrent":{"source":"js","vm":"shared","script":"state.loadpoints[1].maxcurrent = maxcurrent"},"phases1p3p":{"source":"js","vm":"shared","script":"state.loadpoints[1].phases = phases === 1 ? 1 : 3"},"tos":true}'),
  (15, 1, 'sgready', '', '', '{"features":["heating","integrateddevice","continuous","switchdevice"],"setmode":{"source":"js","vm":"shared","script":"state.heatpump.mode = mode"},"getmode":{"source":"js","vm":"shared","script":"state.heatpump.mode"},"power":{"source":"js","vm":"shared","script":"heatPower()"},"temp":{"source":"js","vm":"shared","script":"heatTemp()"},"limittemp":{"source":"const","value":65}}');

-- vehicles
INSERT INTO configs (id, class, type, title, icon, value) VALUES
  (16, 3, 'custom', '', '', '{"title":"blue e-Golf","capacity":44,"soc":{"source":"js","vm":"shared","script":"state.loadpoints[0].vehicleSoc"},"range":{"source":"js","vm":"shared","script":"44 * state.loadpoints[0].vehicleSoc / 15"}}'),
  (17, 3, 'custom', '', '', '{"title":"white Model 3","capacity":80,"soc":{"source":"js","vm":"shared","script":"state.loadpoints[1].vehicleSoc"},"range":{"source":"js","vm":"shared","script":"80 * state.loadpoints[1].vehicleSoc / 17"},"status":{"source":"const","value":"B"},"limitsoc":{"source":"const","value":90}}'),
  (18, 3, 'template', '', '', '{"template":"offline","title":"green Honda e","capacity":8}');

-- loadpoints. Heat pump: one phase, 16 A is its boost power and the surplus it needs, limit at the top of the displayed range
INSERT INTO configs (id, class, type, title, icon, value) VALUES
  (19, 5, '', '', '', '{"title":"Carport","charger":"db:13","meter":"db:11","vehicle":"db:16","defaultMode":"smart"}'),
  (20, 5, '', '', '', '{"title":"Garage","charger":"db:14","meter":"db:12","vehicle":"db:17","defaultMode":"off"}'),
  (21, 5, '', '', '', '{"title":"Heat pump","charger":"db:15","defaultMode":"smart","phasesConfigured":1,"minCurrent":16,"limitSoc":70,"ui":{"minTemp":30,"maxTemp":70}}');

-- tariffs: grid, feed-in, solar, co2, temperature
INSERT INTO configs (id, class, type, title, icon, value) VALUES
  (22, 4, 'custom', '', '', '{"forecast":{"source":"js","vm":"shared","script":"demo.rates.grid()"}}'),
  (23, 4, 'fixed', '', '', '{"price":0.08}'),
  (24, 4, 'custom', '', '', '{"tariff":"solar","forecast":{"source":"js","vm":"shared","script":"demo.rates.solar()"}}'),
  (25, 4, 'custom', '', '', '{"tariff":"co2","forecast":{"source":"js","vm":"shared","script":"demo.rates.co2()"}}'),
  (26, 4, 'custom', '', '', '{"tariff":"temperature","forecast":{"source":"js","vm":"shared","script":"demo.rates.temperature()"}}');

-- history entities, in the order history() writes their values. The schema already holds home as id 1
INSERT INTO entities (id, "group", name, title, is_temp) VALUES
  (2, 'pv', 'db:1', 'South roof', 0),
  (3, 'pv', 'db:2', 'Garage roof', 0),
  (4, 'pv', 'db:3', 'Balcony', 0),
  (5, 'battery', 'db:4', 'Basement', 0),
  (6, 'consumer', 'db:5', 'Fridge', 0),
  (7, 'consumer', 'db:6', 'Dishwasher', 0),
  (8, 'consumer', 'db:7', 'Washing machine', 0),
  (9, 'consumer', 'db:8', 'Dryer', 0),
  (10, 'consumer', 'db:9', 'E-bike', 0),
  (11, 'grid', 'grid', 'grid', 0),
  (12, 'loadpoint', 'db:19', 'Carport', 0),
  (13, 'loadpoint', 'db:20', 'Garage', 0),
  (14, 'loadpoint', 'db:21', 'Heat pump', 1),
  (15, 'forecast', 'forecast', 'forecast', 0),
  (16, 'temperature', 'temperature', 'temperature', 1);

-- demo marks the database as seeded
-- interval 3s, grid charging limit as in profiles.go, loadpoints share the color of their main car
INSERT INTO settings (key, value) VALUES
  ('demo', 'true'),
  ('title', 'Demo Mode'),
  ('interval', '3000000000'),
  ('timezone', 'Europe/Berlin'),
  ('gridMeter', 'db:10'),
  ('pvMeters', 'db:1,db:2,db:3'),
  ('batteryMeters', 'db:4'),
  ('consumerMeters', 'db:5,db:6,db:7,db:8,db:9'),
  ('tariffRefs', '{"grid":"db:22","feedIn":"db:23","solar":["db:24"],"co2":"db:25","temperature":"db:26"}'),
  ('batteryGridChargeLimit', '0.2'),
  ('deviceColors', '{"Heat pump":"#EC4899","Carport":"#60A5FA","blue e-Golf":"#60A5FA","Garage":"#22D3EE","white Model 3":"#22D3EE","green Honda e":"#10B981"}');
