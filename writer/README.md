# YesNAS Writer

A desktop app that writes the YesNAS system image to a USB drive: download the latest image from the release
center (or one of the five before it, or pick a local `.img` / `.iso`), choose a drive, write, read back to verify,
eject.

Network settings (Wi-Fi, a fixed wired address, the NAS's name) can be set before writing. After verifying, they go
into `config.ini` on the drive's `YesNAS-USB` volume, which YesNAS reads when it starts; only the keys that were set
change. Wi-Fi networks are listed with CoreWLAN, which macOS answers only for apps allowed to use Location.

macOS only for now; Windows and Linux are planned (see `disk_other.go`, `open_other.go`).

## How it stays safe

- The release notes from up.yuzbit.com must carry a valid ed25519 signature (same key as YesNAS); the download must
  match their size and sha256. Cached images are hashed again before use.
- Only removable external USB / SD drives are offered. Internal disks, the disk macOS runs from and the disk holding
  the image never appear.
- The drive is checked again just before writing; if it changed or was unplugged, nothing is written.
- Write access comes from macOS's `authopen`, which shows the system password prompt and hands back a file
  descriptor. Nothing in the app runs as root.
- After writing, the drive is read back and must hash to the image's sha256.
- A drive bigger than any common USB stick (over 260 GB) is marked, and erasing it needs an extra tick.

## Build

Needs Go, Node and the Wails v2 CLI (`go install github.com/wailsapp/wails/v2/cmd/wails@latest`).

```sh
wails build                  # build/bin/YesNAS Writer.app
wails dev                    # live reload
go test ./...                # unit tests
```

To try writing without a USB drive, build with `-tags imagetest`, which also lists attached disk images:

```sh
diskutil image attach --noMount ram://2600000         # prints /dev/diskN
WRITER_RAMDISK=diskN go test -tags imagetest -run RAMDisk -v .
```

## Updates and releases

Writer is the app `yesnas-writer` at up.yuzbit.com, platform `macos` (one universal DMG). On launch it asks for a
newer stable release; the answer must be signed like the image's. If there is one, a link next to the version number
(bottom left) opens its DMG. The version lives only in `info.productVersion` in `wails.json`; the build number
follows it (1.2.3 → 1002003).

To release, bump the version, then:

```sh
scripts/package-mac.sh       # build, sign with Developer ID, notarize, staple → build/dist/YesNAS-Writer-<version>.dmg
scripts/release yesnas-writer <version> <build> macos=build/dist/YesNAS-Writer-<version>.dmg   # from the releases repo
```

`package-mac.sh` needs a Developer ID Application certificate in the keychain and notarytool credentials saved as
the profile `yesnas-notary`.
