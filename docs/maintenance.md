# Maintaining a hotspot

Updating, backing up and recovering the Pi. For the hub, see
[Running a hub](../deploy/README.md).

The commands need a shell on the Pi: with keyboard and screen, over the USB serial
console, or over SSH. SSH is off by default; to switch it on, put an empty file named
`ssh` on the boot partition of the card. Change the password of the Pi's `admin` user
first.

## Where things are

| Path | Contents |
|---|---|
| `/usr/local/bin/dmr-edge` | the program |
| `/etc/default/dmr-edge` | [options at start](settings.md#options-at-start) |
| `/var/lib/dmr-edge/config.json` | settings |
| `/var/lib/dmr-edge/dispatch.db` | accounts, calls, messages, positions, radios |
| `/var/lib/dmr-edge/recordings/` | recorded calls |
| `/var/lib/dmr-edge/tls.crt`, `tls.key` | certificate of the web interface |
| `/var/lib/dmr-edge/ap-key` | random key of the setup access point |

The log is on the Log tab or in `journalctl -u dmr-edge`. It is kept in memory only, to
spare the card, and is gone after a reboot.

## Update

Build the new version on your computer and copy it over:

```sh
git pull
make ui edge
scp dist/dmr-edge-linux-armv7 admin@dmr-edge.local:/tmp/dmr-edge
```

Then on the Pi:

```sh
sudo systemctl stop dmr-edge
sudo cp -p /usr/local/bin/dmr-edge /usr/local/bin/dmr-edge.old
sudo install -m 755 /tmp/dmr-edge /usr/local/bin/dmr-edge
sudo systemctl start dmr-edge
dmr-edge -version
```

Settings and data stay. If the new version doesn't work, install `dmr-edge.old` the same
way. Read the [changelog](../CHANGELOG.md) first, and make a backup.

## Backup

```sh
sudo systemctl stop dmr-edge
sudo tar czf ~/dmr-edge-backup.tar.gz -C /var/lib/dmr-edge .
sudo systemctl start dmr-edge
```

Copy the file to another computer and delete it from the Pi. It contains passwords and
keys, so keep it somewhere safe.

To restore it, for example on a new card, copy it to the home directory there:

```sh
sudo systemctl stop dmr-edge
sudo tar xzf ~/dmr-edge-backup.tar.gz -C /var/lib/dmr-edge
sudo systemctl start dmr-edge
```

## Configuring from the SD card

Save a file named `dmr-provision.json` on the boot partition, which any computer can
read. At the next start, the Pi takes over what is in it and deletes it. This works at
any time, not just at the first start. Anything the file doesn't mention stays as it is.

[`image/dmr-provision.example.json`](../image/dmr-provision.example.json) is a complete
example, and [`image/provision.schema.json`](../image/provision.schema.json) lists the
most common fields. If the file isn't valid JSON, it is renamed to
`dmr-provision.invalid.json` and nothing changes.

## Forgotten password

Another admin can set a new one under Users. Otherwise, put this on the boot partition
as `dmr-provision.json` and start the Pi:

```json
{ "admin": { "username": "admin", "password": "a new password" } }
```

It needs at least 8 characters. If the account exists, it gets this password; if not, it
is created as an admin. Everything else stays. Anyone who can take the card out can do
this, so keep the device where you can trust people.

## Starting over

This deletes all settings, accounts, recordings and messages:

```sh
sudo systemctl stop dmr-edge
sudo find /var/lib/dmr-edge -mindepth 1 -delete
sudo reboot
```

The device then starts like a new one, with `admin` / `admin` on the display. Known Wi-Fi
networks are part of the settings, so have a network cable ready.
