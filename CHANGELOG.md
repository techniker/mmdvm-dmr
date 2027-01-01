# Changelog

Newest version first. Each version is a tag in the repository.

## Unreleased

- New documentation: user guide, settings, maintenance and this changelog.
- The hint for Basic Privacy no longer says that Enhanced Privacy can't be decrypted.

## 0.1.48 (2027-01-01)

Hub only. **Update if you use 0.1.47 with pairing.**

- A removed hotspot could stay connected by leaving out its regular status packets. It
  is now logged out within seconds in any case.
- A pairing code can no longer be used to take the place of a hotspot that is already
  paired. To pair a hotspot again, delete it from the list first.

## 0.1.47 (2027-01-01)

- Hotspots can be paired with a hub by a code. Each gets its own password.
- The first account of a hub needs a setup code from its log.
- New setting "Address for hotspots" on the hub, for a VPN or another port.
- Hotspots are disconnected when they are removed from the list or their password
  changes. If you change the default password of a hub, hotspots that use it have to be
  given the new one.
- Saving the hub's settings no longer overwrites hotspots that were added meanwhile.

## 0.1.46 (2027-01-01)

- The public status page no longer shows talker aliases, which often contain names.

## 0.1.45 (2027-01-01)

**Security update.** Please install it if your device can be reached by others.

- A malformed position packet from a radio could stop a hotspot.
- A single forged network packet could disconnect a hotspot from the hub.
- The limit for failed logins could be bypassed or used to lock others out. Behind a
  reverse proxy, set `DMR_TRUSTED_PROXIES` from now on.
- The public status page showed user names and announcement texts.
- The key of the setup access point could be guessed from the serial number. Devices
  without a key of their own get a new random one, shown on the display.
- Invalid positions, oversized audio files and unsafe sound card names are refused.
- The image build checks its downloads.

Also new:

- Show all calls on one page, and delete all recordings at once.
- Fixed: after using HTTPS, signing in over HTTP could fail despite the right password.

## 0.1.44 (2026-12-25)

- MQTT: other programs can send texts, alerts and speech and query radios.
- Click a radio in the list to keep it at the top.
- The talk target returns to a home talkgroup after a call.
- Private calls go out on the channel where the radio was last heard.
- Fixed: new talkgroups were missing after a page refresh and in announcements, or were
  overwritten when other settings were saved.
- The console fits on a phone without scrolling sideways.

## 0.1.43 (2026-12-24)

- Calls from a remote monitor are visible and audible to admins only.

## 0.1.42 (2026-12-24)

- Disable and enable Motorola radios over the air.
- Remote monitor, once its frame has been recorded from a radio.
- Actions for every radio in the directory.

## 0.1.41 (2026-12-24)

- Security fixes in Go and in libraries.
- A new password signs the user out everywhere else, and open pages close when an
  account loses its rights.

## 0.1.40 (2026-12-24)

- An admin account from the provisioning file replaces the default login `admin` /
  `admin` completely.

## 0.1.39 (2026-12-24)

- SD card image for the Raspberry Pi 4. A new device shows its address and login on the
  display.
- Fixed: the status page failed when a radio started on two channels at once.

## 0.1.38 (2026-12-16)

First version in this repository.
