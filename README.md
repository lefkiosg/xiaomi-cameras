<img src="assets/icon.svg" width="64" height="64" alt="">

# Xiaomi Cameras

Watch Xiaomi outdoor cameras on a Windows PC: live video, the recordings on the
base station's memory card, and the camera settings.

![Live page with the cameras and their latest clips](docs/live.png)

An unofficial app, not made or approved by Xiaomi. It uses Xiaomi's undocumented
services, so it can stop working at any time. Use it at your own risk.

## Install

1. Download the light or the full version from [Releases](../../releases) and unpack it.
2. Start the program. It is not signed, so Windows may show a warning the first time:
   choose **More info**, then **Run anyway**. You can also build it yourself, see below.
3. It opens its own window in Google Chrome (or Edge). Sign in with the Xiaomi
   account the cameras belong to.

It needs 64-bit Windows 10 or 11.

## Screenshots

The pictures are drawn examples, not real recordings.

| Recordings | One event, two cameras |
| --- | --- |
| ![Recordings of a day](docs/recordings.png) | ![Two cameras played side by side](docs/event.png) |

![Detections per day and by time of day](docs/activity.png)

## Two versions

| | Light | Full |
| --- | --- | --- |
| Program | `xiaomi-cameras-light.exe` | `xiaomi-cameras.exe` |
| Live view, recordings, player, stars and notes, snapshots, copying clips, battery, alerts, camera settings | yes | yes |
| Clip search with AI, rules, events, films, activity, unusual hours, the wall | no | yes |

Both use the same sign-in, settings and files, so you can switch at any time: start the
other one and it takes over, unless the first is recording, saving clips or making
a film. Only one runs at once, because a base station serves one connection. "Start with
Windows" starts the version you opened last. Rules rest while the light version runs.

## What it does

Events, films, rules, activity, the wall and the search are in the full version only.

- Live view of one or all cameras with sound, digital zoom (mouse wheel), look back
  up to a minute, full screen and a pop-out window. The light, the siren, night vision and
  picture quality are at hand beside the picture
- Beside it the latest clips of all cameras, and how busy today is compared with usual
- Snapshots and recordings of the live view, with a library to look through them
- Clips of all cameras together: a calendar, a ribbon of the day with one lane per
  camera, thumbnails, and filters for camera, person, vehicle, pet or package
- A player with frame steps, 0.25× to 8× speed, zoom, and one clip after another
- Stars and notes on clips. Starred clips are copied to the PC and always kept
- Events: what several cameras filmed within a minute of each other, played side by
  side in sync
- Films: cut a part out of a clip, or join many clips into one video, in the original
  quality
- Rules, such as "a person at the gate between 22:00 and 06:00: light on for 3 minutes,
  record, send an alert". They can also call a web address, for a smart home
- A wall for a spare screen: all cameras and a clock. A camera that sees something
  goes live and gets the large place
- An icon next to the clock, and alerts with buttons to play the clip, watch live or
  pause alerts for an hour
- Saves single clips, a selection, whole days, or every new clip automatically, and
  can delete old copies after a number of days
- Activity: detections per day, by time of day and by weekday, compared with the
  period before, those at unusual hours, and export as CSV
- Windows alerts about detections and about camera problems (offline, low battery,
  memory card trouble, days with little sun), also while the window is closed. With
  quiet hours, a pause, and a switch per camera
- Search clips by describing them, such as "white van", entirely on the PC
- Ctrl+K finds every page, camera and command. `?` lists the shortcuts
- Dark and light colours
- The home (often its address) and room of each camera from Mi Home, with a map link
- Settings: night vision, detection, clip length, lights, alarm and more
- Battery and solar history per camera: energy or charging time per day, power
  through the day, battery level, and use without sun
- Talking through the camera (experimental)

## Supported cameras

| Camera | Live | Recordings | Settings |
| --- | --- | --- | --- |
| Solar Outdoor Camera BW400 Pro with base station | yes | yes | yes |
| Outdoor Camera BW300 with base station | yes | yes | yes |

The BW300 sleeps between recordings, so its live view takes about 25 seconds to
open, or up to a minute right after it was stopped. Other Xiaomi models that use
the CS2 protocol may work, but none have been tried.

## Good to know

- **Connection.** The app tries the local network first and falls back to
  Xiaomi's relay server, as the phone app does away from home. The relay needs
  internet access. Video is encrypted between the camera and the PC.
- **Finding cameras.** The list comes from your Xiaomi account, which also
  issues the keys to connect, so a new or reset camera must first be added in Mi
  Home. The app looks again every five minutes, when a window opens, when a
  camera cannot be reached, and with **Find cameras**.
- **One connection.** A base station serves one connection at a time and hangs
  up on others. Clips that wait to be saved are tried again.
- **Recordings** of the live view start a new file every 15 minutes, so a crash or
  power cut costs little. The PC does not go to sleep by itself meanwhile.
- **Disk space.** Copying clips stops when less than 2 GB is free, and recording
  when less than 1 GB is.
- **Old copies.** "Keep copied clips for" is off at first. It deletes copied clips for
  good once both the clip and its copy are older than that. Starred clips, clips with
  a note, snapshots, films and recordings stay. Deleting something yourself moves it to the
  recycle bin, and a copy you deleted is not made again automatically. The app never
  deletes anything from a memory card.
- **Quiet hours** and pauses hold back alerts about detections, not about camera
  problems.
- **Rules** run while the app runs, whether alerts are on or not. They act late, often half a
  minute or so, because the app learns from Xiaomi's log what a camera saw. A light that a
  rule switched on goes off again by itself, also after a crash once the app
  runs again. A light that was on already is left alone. Quiet hours do not apply to
  alerts of rules; a pause does. No rule can sound the siren.
- **Films** are copied, not encoded again, so they take seconds. A film can only hold one
  video format: cameras with different formats get a film each. Some players
  begin a cut film up to a few seconds early, at the full picture before the cut.
- **The wall** shows pictures of the latest clips, and live video for a minute after a
  detection or a click. "Always live" keeps all cameras awake, which empties batteries.
- **Folders.** A camera keeps its folder when it is renamed in Mi Home.
- **Lost connection.** With alerts or copying on, a notification tells when Xiaomi
  cannot be reached for about 20 minutes or wants you to sign in again.
- **Battery.** Cameras stream only while you watch or record. Live views stop
  two minutes after the window is hidden, except in the pop-out window.
- **H.265.** The BW400 Pro sends H.265 video. Chrome plays it with a graphics
  card that supports it. Edge may need the HEVC extension from Microsoft Store.
- **Battery history.** The BW300 logs its solar charging every 15 minutes. The
  app copies that log, which Xiaomi deletes after about 90 days, and keeps it for
  good. The BW400 Pro has no such log, so the app reads its battery every 15
  minutes while it runs.
- **Detections.** The app copies Xiaomi's detection log, which holds about 90
  days, and keeps it for good. With alerts on it asks for news every 20 seconds.
  That is a request to Xiaomi and does not wake the cameras. Clips the camera did
  not recognise anything in stay unlabelled, unless they continue a labelled one.
- **Unusual hours.** A detection is unusual if the camera saw the same kind of
  thing within an hour of that time of day on at most one of the 28 days before.
  This needs 14 days of history.
- **Search.** Optional, set up under Recordings or Settings. It downloads 310 MB
  (SigLIP and ONNX Runtime, checked against fixed SHA-256 sums) and then compares
  words with the preview picture of each clip. It does not look at the rest of
  the clip, and it always shows the closest matches, even poor ones. It needs
  Microsoft's Visual C++ Redistributable 14.44 or newer, and says so if that is missing.
- **Background.** While copying new clips, alerts, rules or battery readings are
  on, the app keeps running after its window closes. Otherwise it ends after two
  minutes. Quit it under Settings or with the icon next to the clock.

## Files

| What | Where |
| --- | --- |
| Clips, recordings, films, snapshots | `Videos\Xiaomi Cameras` (can be changed) |
| Settings, sign-in token, battery history, detections, rules, stars and notes | `%APPDATA%\XiaomiCameras` |
| Thumbnails, played clips (up to 4 GB), search model and index, log | `%LOCALAPPDATA%\XiaomiCameras` |

The password is never stored. The sign-in token is encrypted for your Windows
account. The window talks to a server on `127.0.0.1:28450` that only accepts
browsers opened by the app.

`firewall.ps1`, in the download and under `scripts`, lets cameras answer over the
local network. The relay does not need it. Run it as administrator from the folder
of the program: `powershell -ExecutionPolicy Bypass -File .\firewall.ps1`. Add
`-Remove` to take the rule away again.

## Build

`scripts\build.ps1`, with Go 1.26 or newer, builds both versions into `dist`. They share all code;
what only the full one has is behind the constant `full` (`internal/app/edition_*.go`)
and `full()` in the window. A plain `go build` makes the full version, `-tags light`
the light one.

## Support

The app is free. If it is useful to you, you can
[support its development on Ko-fi](https://ko-fi.com/lefkios).

## License

GPL-3.0, see [LICENSE](LICENSE). Notices of the code it uses are in
[THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt). `internal/cs2` contains code from
[go2rtc](https://github.com/AlexxIT/go2rtc) (MIT) and
[MiHomeHub](https://github.com/Feiyudevs/MiHomeHub) (GPL-3.0).
`internal/micloud` is adapted from go2rtc. The optional
search downloads [SigLIP](https://huggingface.co/google/siglip-base-patch16-224)
(Apache-2.0, converted by Xenova) and
[ONNX Runtime](https://github.com/microsoft/onnxruntime) (MIT). This project is not affiliated with
Xiaomi. Xiaomi is a trademark of its owner.

Created in [T3 Code](https://t3.codes).
