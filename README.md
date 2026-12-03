# MEE216

A 16 layered easy to use encryption system.

Lock files, folders and messages with a password. One small program for Windows,
macOS and Linux, nothing else to install, nothing sent over the internet.

> **Honest notice:** MEE216 uses established ciphers, but it has not had an
> independent security audit, and no software is uncrackable. Read
> [SECURITY.md](SECURITY.md) for what it can and cannot protect against.

## Download and open

Releases are in `dist/` after a [release build](#building).

| System | File | Then |
|---|---|---|
| Windows 10 or later | `dist/windows/…-windows-x64.zip` (or `arm64`) | Extract all, double-click `MEE216.exe` |
| macOS 13 or later | `dist/macos/…-macos-universal.zip` | Unzip, drag to Applications, open |
| Linux | `dist/linux/…-linux-x64.tar.gz` (or `arm64`) | Unpack, run `./install.sh` or `./mee216` |

MEE216 opens in your web browser as a plain, lightweight page that talks only to
the program on your own computer. Press **Quit** when you are done.

The releases are not signed with paid publisher certificates, so Windows and
macOS warn on first start. Each package's `README.txt` explains how to check the
download against `dist/SHA256SUMS.txt` and continue.

## Features

- **Lock and unlock** files and whole folders, by choosing them or dragging
  files in
- **Check** that a locked file is intact without unlocking it to disk
- **Change the password** of a locked file
- **Messages:** lock text into a block you can paste into email or chat
- **Recovery key** as a way back in if the password is forgotten; copy, save or
  print it
- **Keyfile** as a second thing needed to open
- **Three protection levels** that control how costly each password guess is
- **Passphrase and password generator**, with a strength meter
- Hide the file name, pad the size, optionally delete originals after checking
- Progress with time remaining, and cancel
- Never overwrites; a failed or cancelled task leaves no partial result behind
- Built-in help and self-test
- Full command line

## The three things to remember

1. Nobody can reset your password. Without it or your recovery key, locked files
   stay locked forever.
2. A long password matters most. Six random words are excellent.
3. Keep backups. A damaged locked file cannot be opened.

## How it protects data

Your password is stretched with **Argon2id** (256 MiB to 1 GiB of memory per
guess). Data is then encrypted **16 times**, cycling through AES-256-GCM,
XChaCha20-Poly1305, Twofish-256-GCM and XSalsa20-Poly1305. Every layer has its
own key and its own tamper check. The full specification is in
[docs/FORMAT.md](docs/FORMAT.md).

## Command line

On Windows the command is `.\MEE216.exe`.

```
mee216 lock "Tax papers"                      # makes "Tax papers.mee216"
mee216 lock --recovery --level high notes.txt
mee216 unlock notes.txt.mee216 -o restored
mee216 verify notes.txt.mee216
mee216 passwd notes.txt.mee216
mee216 genpass
mee216 help
```

Passwords are typed when asked. For scripts, `--password-stdin` reads them from
standard input.

## Building

Needs [Go](https://go.dev/dl/) 1.27 or later.

```
go test ./...                # all tests (add -short to skip the release build)
go run ./cmd/mee216          # run from source
go run ./tools/release       # build every release into dist/
```

Release builds are repeatable: the same source, version and Go version produce
byte-identical packages, so anyone can confirm that a download matches this code.

| Folder | Contents |
|---|---|
| `internal/engine` | Keys, the 16-layer cascade, the file format |
| `internal/vault` | Files, folders and messages |
| `internal/app` | The window: local server and web page |
| `internal/passwords`, `internal/friendly` | Password help and error messages |
| `cmd/mee216` | Command line and startup |
| `tools/release` | Packaging |

Design notes are in [docs/DESIGN.md](docs/DESIGN.md).

## Licence

[GNU AGPL v3 or later, with the HWABAG License Modifier](LICENSE). The modifier
requires [HWABAG.png](HWABAG.png) to stay at the top level. The copyright notice
and third-party notices are in [NOTICE.md](NOTICE.md). Releases 1.0.0 and 1.1.0
were published under the MIT License.
