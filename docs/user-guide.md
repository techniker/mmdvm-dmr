# User guide

How to work with the console, page by page. What you can do depends on your account:

| Role | May |
|---|---|
| Viewer | watch, listen and play recordings |
| Dispatcher | also talk, send texts, query radios, handle emergencies and edit the radio directory |
| Admin | also change settings and accounts, disable radios and open their microphones |

For setting up a device, see the [README](../README.md#set-up-a-hotspot). All settings
are explained in [settings.md](settings.md).

## Console

![Console with channels on the left, the current caller in the middle and messages on the right](screenshots/console.png)

**Sound.** Browsers only play sound after a click, so click anywhere once. Under
Playback you choose whether you also want to hear your own transmissions, other
dispatchers and announcements. Calls from radios and emergencies always play. Voice
boost evens out loud and quiet speakers.

**Channels.** Each timeslot is a channel. Monitor switches its sound on or off in your
browser, and next to it are mute and volume. With Follow activity, the caller panel
jumps to whichever channel somebody is talking on.

**Radios.** The list shows the radios the system knows, registered ones first. Click a
radio to keep it at the top with all its actions, whoever calls in the meantime. Show
last caller brings the normal view back.

### Talking

1. Choose channel and target with Change. The target is a talkgroup or a single radio.
2. Hold the talk key or the space bar, and wait until it says On air.
3. Let go when you are done. The channel stays reserved for you for a moment, so you
   can go on talking.

Radios have priority: if somebody is already talking, your request may be refused. The
microphone only works over HTTPS, and the browser asks for permission the first time.

If a home talkgroup is set, the target returns to it some seconds after a call. The
countdown is next to the target.

### Actions for a radio

| Button | What it does |
|---|---|
| Check | asks the radio whether it can be reached |
| Alert | makes the radio ring (call alert) |
| Battery | reads the battery level, Motorola IMPRES batteries only |
| Locate | asks for the position once |
| Track | asks for the position at an interval, until you press Stop tracking |
| Text | opens the messages with this radio |
| Call | sets the talk key to a private call with this radio |
| Monitor, Disable, Enable | admins only, see [the README](../README.md#disabling-a-radio-and-remote-monitor) |

The result appears below the button. `acked` means that the radio answered, `timeout`
that it didn't. The radio may be off, out of range, or not programmed for the function.

### Messages

Enter a radio or talkgroup ID, or pick a conversation. A text may have 140 characters;
Enter sends it, Shift+Enter starts a new line. Texts to a radio are repeated until it
confirms them, three times at most. Texts to a talkgroup are never confirmed.

### Emergencies

![Red banner with the emergency of a radio and the buttons Acknowledge and Clear](screenshots/emergency.png)

An emergency shows a red banner on every page and sounds an alarm.

1. **Acknowledge** tells everyone that you are dealing with it. The radio gets its
   acknowledgement over the air and stops repeating the alarm, unless that is switched
   off in the settings.
2. **Clear** ends the emergency and removes the banner.

Silence alarm here turns off the sound in your browser only.

## Map

![Map with several radios and the track of one of them](screenshots/map.png)

The map shows the last known position of each radio. Select a radio to see its track of
the last 1, 6 or 24 hours. If the map server can't be reached, the positions are drawn
without a map; Plot without tiles does the same by choice.

## Calls

![Call list with the details of one call](screenshots/recordings.png)

Select a call to play it, download it, or add tags and notes. You can search by radio,
target, tag and text. Show all calls loads the complete list instead of the newest part.

Dispatchers can delete single or selected calls. **Delete all recordings** is for
admins: you choose whether the call list stays, and type `DELETE` to confirm. It covers
all calls, not just the ones shown, and can't be undone.

Old recordings are deleted automatically, on a hotspot after 30 days and on a hub after
90, unless you change that. Their entries in the list stay.

## Radios

The directory assigns callsign, name, unit and notes to radio IDs. Radios appear by
themselves when they register or call; Add radio enters one beforehand. Edit also shows
the actions for a radio. Removing a radio only deletes its entry: it comes back when it
calls again.

## Announcements

Choose channel and target at the top, then play one of these:

- **Audio files.** Upload a file in any format your browser can play.
- **Speech.** Type a text, listen with Preview and send it with On air. `{callsign}`,
  `{time}`, `{date}` and `{weekday}` are filled in.

Announcements wait until the channel is free. What is playing or waiting is listed at
the top, where you can stop it.

Admins can also set up a schedule:

- **Station ID** at an interval, if you like only after there was traffic.
- **Time and date**, aligned to the clock: every 60 minutes means on the hour.
- **Events** that speak a text once, on chosen weekdays, or at an interval.

Run now sends any of them immediately, which is a good way to test.

## Paging

![Form for a page and the list of sent pages](screenshots/paging.png)

On a hotspot with paging switched on, you can send texts, numbers or plain tones to
POCSAG pagers. Pick a pager from the list or enter its address (RIC). Numeric pagers
show only digits, space and `- ( ) * U`. DMR pauses for a second or two while a page is
sent. Pagers don't answer, so "Sent" only means that the page went out. The list of
sent pages starts empty after a restart.

## Status

The status page shows channels and the calls last heard. It is visible without signing
in until you switch that off in the settings. Visitors without an account see radio IDs
and callsigns, but no names, texts or positions, and they can't listen.

## Administration

Under Settings, admins find these tabs:

| Tab | For |
|---|---|
| Settings | all options, see [settings.md](settings.md) |
| Users | accounts, roles and passwords. A new password signs that user out everywhere else |
| Talkgroups | the talkgroups that can be picked in the console, each with its timeslot |
| Hotspots | hub only: connected hotspots |
| Modem | hotspot only: signal strength, bit error rate and state of the hat |
| System | load, temperature, free space, restart |
| Log | the latest log lines |

![Modem page with graphs of signal strength and bit error rate](screenshots/modem.png)

The bit error rate tells you most about reception: below 1 % is very good, above 5 %
speech breaks up, and at about 15 % nothing can be decoded.
