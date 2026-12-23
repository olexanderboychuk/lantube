# LanTube iOS wrapper app — build from Linux with xtool

A real home-screen app that loads your LanTube server in a web view. As a real
app it keeps audio playing through app-switch **and screen lock**, and the
video gets the system Picture-in-Picture control — things Apple forbids in
home-screen PWAs.

Built and installed entirely from this Linux box with [xtool](https://github.com/xtool-org/xtool);
no Mac needed.

## One-time setup (~30 min, mostly downloads)

1. **Swift 6.4 toolchain** for your distro: <https://swift.org/install/linux>
   → `swift --version` should print 6.4.
2. **usbmuxd** (talks to the iPhone over USB):
   ```sh
   sudo apt-get install usbmuxd libimobiledevice-utils
   ```
   Verify later with `ideviceinfo` once the phone is plugged in.
3. **Xcode XIP** — needed only as the source of the iOS SDK; nothing Mac-ish
   runs. Download **Xcode 27.1** `Xcode.xip` (~15 GB) from
   <https://developer.apple.com/download/all/?q=Xcode> in a browser (Apple ID
   login required).
4. **xtool** itself:
   ```sh
   curl -fL "https://github.com/xtool-org/xtool/releases/latest/download/xtool-$(uname -m).AppImage" -o xtool
   chmod +x xtool && sudo mv xtool /usr/local/bin/
   ```

## Configure (once)

```sh
cd ios
xtool setup
```

- Login mode: choose **1: Password** (works with a free Apple ID; it uses
  private Apple APIs — some people make a throwaway Apple ID for it).
- When asked, give the path to your downloaded `Xcode.xip`; xtool extracts the
  iOS SDK from it.
- Check: `swift sdk list` should print `darwin`.

## Edit the URL

Open `Sources/LanTube/LanTubeApp.swift` and set `SITE_URL` to your server
(same address the PWA uses). `xtool.yml` has the bundle ID; free accounts get
an `XTL-xxxx.` prefix automatically — that's expected, leave it.

## Install

```sh
cd ios
xtool dev
```

First run compiles the iOS Swift modules (a few minutes; fast afterwards),
then signs and installs. On the iPhone:

1. Plug in over USB, tap **Trust** on the pairing dialog (if xtool errors right
   after pairing, just run `xtool dev` again).
2. If told to enable **Developer Mode**: Settings → Developer → Developer Mode
   → on, reboot, then `xtool dev` again.
3. First launch shows *Untrusted Developer*: Settings → General →
   VPN & Device Management → your Apple ID → **Trust**.

The LanTube icon is on the home screen. `xtool dev` again after every code
change. Free Apple ID signatures expire after 7 days — rerun `xtool dev` to
renew.

## Playback behavior inside the app

- Audio, including video sound, keeps playing when you switch apps or lock the
  screen; lock-screen widget controls it (`UIBackgroundModes: audio`).
- The video's own controls include the system PiP button. Also set
  Settings → General → Picture in Picture → **Start PiP Automatically: Auto**.

## Troubleshooting

- Self-signed server cert that the phone doesn't trust: the page won't load.
  Either install the cert profile on the phone (you likely already did for the
  PWA), or add to `Info.plist` before `</dict>`:
  ```xml
  <key>NSAppTransportSecurity</key>
  <dict><key>NSAllowsArbitraryLoads</key><true/></dict>
  ```
