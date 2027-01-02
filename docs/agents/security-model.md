# Security Model

Whom evcc trusts and where its secrets live. HTTP authentication is covered in
[API Security](api-security.md).

## Trust Boundaries

- **Network.** A trusted home network, see
  [Threat Model](api-security.md#threat-model).
- **Host.** The operating system user that runs evcc is fully trusted, and so
  is everyone who can read its files: root, the container host, whoever holds
  the storage medium. evcc does not defend against them.
- **Off the host.** Whatever leaves the machine needs its own protection:
  backup files, API responses, logs and problem reports.

## Data at Rest

Secrets are stored in readable form. Operating system file permissions protect
them, disk encryption protects the storage medium. evcc adds no encryption of
its own: it starts unattended and needs the secrets to talk to devices, so a
key would sit next to the data, readable by the same user.

- **Database.** The `configs` table holds device, vehicle and tariff
  configuration including passwords and tokens. The `settings` table holds
  service settings (MQTT, InfluxDB, messaging), OAuth tokens, the sponsor token,
  the password of the automatic backup and the JWT signing secret. `evcc.db-wal` and `evcc.db-shm` next to the
  database carry the same data.
- **`evcc.yaml`.** Optional config file with the same kind of secrets.

Admin password and API key are the exception, they are stored as bcrypt hashes.

## File System

| Installation          | Process user        | Database                |
| --------------------- | ------------------- | ----------------------- |
| Linux package         | `evcc` system user  | `/var/lib/evcc/evcc.db` |
| Docker                | `root` in container | `/root/.evcc/evcc.db`   |
| Home Assistant add-on | `root` in container | `/data/evcc.db`         |
| Manual start          | invoking user       | `~/.evcc/evcc.db`       |

- evcc creates a missing database directory with mode `0700`. An existing
  directory, such as a package home or a mounted volume, keeps its mode.
- evcc sets no mode on the database file. It follows the umask, usually
  `0644`, so the directory is the barrier. The Linux package creates
  `/var/lib/evcc` with mode `0755`, so every local user can read the database
  there.
- Restore keeps the previous database as `evcc.db.bak` next to the database.
- Backup and restore write a full copy of the database to the temp directory of
  the operating system. The file has mode `0600` and is removed when the
  request ends.
- A `script` plugin runs shell commands as the process user, which equals file
  access. That is why such configs are Critical in the
  [Endpoint Matrix](api-security.md#endpoint-matrix).

## Off the Host

- **Backup.** The file is the full database. It is the one artifact made to
  leave the host, so the UI encrypts it by default, see
  [Backup encryption](api-security.md#backup-encryption).
- **Automatic backup.** The scheduled backup writes the full database gzip
  compressed to the configured folder, with mode `0600`. It can be encrypted
  with a dedicated backup password, which is stored in plaintext with the
  backup configuration. Without encryption, access to that folder, often a
  USB drive or network share, equals access to all stored credentials.
- **API.** Config endpoints return masked params as `***`. Saving `***` keeps
  the stored value.
- **Logs.** Loggers replace secrets registered via `Logger.Redact`. Register
  every password and token an integration receives.
- **Problem reports.**
  [Report a problem](https://docs.evcc.io/en/report-a-problem) in the UI
  collects config, state and logs for a public GitHub post. It requests device
  configs with `private=false`, which replaces private params too, and
  `evcc.yaml` passes `util/redact`. `evcc dump` and `evcc discuss` use the same
  redaction. A new secret outside a template needs an entry in `util/redact`.
