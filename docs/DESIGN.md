# MEE216 design

## Intent

An encryption tool that ordinary people can use without thinking, with heavily
layered ("paranoid") protection underneath, released for Windows, macOS and Linux.

## Goals

- Lock and unlock files, folders and text messages with a password.
- 16 independent encryption layers on all protected data.
- One self-contained program per system. Nothing else to install.
- Hard to lose data by accident: never overwrite, never release unverified output,
  never delete an original before the locked copy has been checked.
- Honest: published format, published limits, no "uncrackable" claim.

## Non-goals

- New cipher algorithms. Every layer is an established, published cipher.
- Messaging, key exchange, cloud sync, accounts.
- Protecting a computer that already runs malware.

## Approaches considered

| Approach | Trade-off |
|---|---|
| Go program with a built-in local web interface (**chosen**) | One static binary per system, cross-built from one machine. The interface runs in the user's browser, so the local server needs careful guarding. |
| Native desktop toolkit | Nicer windows, but needs a separate C toolchain per target system. |
| Python or Node script | Users would have to install a runtime first. |

## Parts

| Package | Job |
|---|---|
| `internal/engine` | Key derivation, the 16-layer cascade, the locked-file format. Knows nothing about the file system. |
| `internal/vault` | Files and folders: safe output naming, archiving, verification, deleting originals, changing passwords. |
| `internal/passwords` | Passphrase and password generation, strength estimate. |
| `internal/app` | The local server and the interface it serves. |
| `internal/friendly` | Error messages worded for people. |
| `cmd/mee216` | Command line, and starting the interface. |
| `tools/release` | Cross-builds `dist/`. |

## Features

Lock and unlock files and folders; drag and drop; built-in file picker; text
messages; recovery key; keyfile; three protection levels; passphrase generator;
strength advice; integrity check; change password; hide the original name; size
padding; optional removal of originals after verification; progress and cancel;
command line; self-test.

The window is deliberately a plain HTML page with no styling: the browser's own
controls, two files, and a size limit enforced by the tests.

The cryptography and file format are specified in [FORMAT.md](FORMAT.md).
