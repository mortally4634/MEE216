# MEE216 locked-file format, version 1

This describes every byte of a `.mee216` file, so that it can be reviewed and so
that files can be opened without this program. All integers are big-endian.
`||` means concatenation.

## Overview

```
header | chunk 0 | chunk 1 | ... | final chunk
```

A random 64-byte **file key** encrypts the contents. The header stores the file
key, itself encrypted under the password, and optionally a second time under a
recovery key.

## Header

| Size | Field |
|---|---|
| 8 | magic `4D 45 45 32 31 36 1A 00` (`MEE216`, `0x1A`, `0x00`) |
| 1 | format version, `1` |
| 1 | flags: bit 0 keyfile required, bit 1 recovery slot present; others zero |
| 4 | Argon2id passes |
| 4 | Argon2id memory in KiB |
| 1 | Argon2id threads |
| 32 | password salt |
| 32 | file salt |
| 32 | recovery salt |
| 320 | password slot |
| 320 | recovery slot (only if flag bit 1) |
| 64 | header MAC |

The first 115 bytes (magic to recovery salt) are the **prefix**.

Readers refuse settings outside: passes 1 to 20, threads 1 to 16, memory from
8 x threads KiB to 2 GiB. This stops a hostile file from exhausting a computer.

Levels written by this program:

| Level | Passes | Memory | Threads |
|---|---|---|---|
| Standard | 3 | 256 MiB | 4 |
| High | 4 | 512 MiB | 4 |
| Maximum | 4 | 1 GiB | 4 |

## Keys

**Password key** (64 bytes):

```
input = "MEE216/v1/password" || uint64(length of password) || password
        || keyfile digest
Argon2id(input, password salt, passes, memory, threads, 64)
```

The password is UTF-8 in Unicode normalisation form NFC. The keyfile digest is
SHA-512 of the whole keyfile (64 bytes), present only if flag bit 0 is set.

**Recovery key**: 32 random bytes `K`. It is written as Crockford base32
(alphabet `0123456789ABCDEFGHJKMNPQRSTVWXYZ`, no padding) of
`K || first 3 bytes of SHA-256("MEE216/v1/recovery-check" || K)`: 56
characters, shown as `MEE216-` and eight groups of seven. Readers ignore case,
spaces and dashes, and read `O` as `0` and `I` or `L` as `1`.

**Layer keys.** Every use of the cascade derives 16 keys of 32 bytes:

```
HKDF-SHA-512(input = secret, salt, info = "MEE216/v1/<use>/layer/<NN>/<cipher>", 32)
```

`NN` is `01` to `16`.

| Use | secret | salt |
|---|---|---|
| `password-slot` | password key | password salt |
| `recovery-slot` | recovery key bytes `K` | recovery salt |
| `payload` | file key | file salt |

## The 16-layer cascade

Layer 1 is applied first (innermost); layer 16 last. The output of each layer is
the input of the next, and each adds a 16-byte authentication tag.

| Layers | `<cipher>` | Nonce |
|---|---|---|
| 1, 5, 9, 13 | `AES-256-GCM` | 12 bytes |
| 2, 6, 10, 14 | `XChaCha20-Poly1305` | 24 bytes |
| 3, 7, 11, 15 | `Twofish-256-GCM` | 12 bytes |
| 4, 8, 12, 16 | `XSalsa20-Poly1305` | 24 bytes |

The nonce is: 8-byte message counter, then one byte that is `1` for a final
message and `0` otherwise, then zeros. Keys are never shared between files or
uses, so a counter never repeats under one key.

The first three ciphers take associated data. `XSalsa20-Poly1305` is NaCl
`secretbox` (tag followed by ciphertext), which has none.

**Slots**: the file key sealed with counter 0, final, associated data = prefix.

**Header MAC**:

```
k   = HKDF-SHA-512(file key, file salt, "MEE216/v1/header-mac", 64)
MAC = HMAC-SHA-512(k, all header bytes before the MAC)
```

## Chunks

The framed stream (below) is cut into pieces of 65536 bytes; the last has 1 to
65536 bytes. Piece `i` is sealed with counter `i`, associated data =
SHA-512(prefix), and the final flag on the last piece only. A full sealed chunk
is 65792 bytes. The final flag makes truncation and extension detectable.

## Framed stream

```
( uint32 length (1..32768) || data )*  ||  uint32 0  ||  zero padding
```

Padding extends the framed stream (including the length marks) to its Padmé
length, at least 1024 bytes. For `n > 1024`:
`e = floor(log2 n)`, `s = floor(log2 e) + 1`, round `n` up to a multiple of
`2^(e - s)`. This hides the exact size at a cost of at most about 12%.

A reader must reject non-zero padding, and must treat output as unverified until
it has authenticated the final chunk.

## Contents

The data carried by the framed stream is:

```
uint32 length (at most 65536) || JSON {"v":1,"kind":K,"name":N} || tar archive
```

`K` is `file`, `folder` or `text`. `N` is a single file or folder name. The
archive is POSIX tar (PAX) holding only ordinary files and folders, every path
beginning with `N`. A `file` or `text` item holds exactly one file named `N`.
Readers reject links, sparse entries, empty, `.` or `..` path parts, and paths
more than 1000 parts deep.

## Text messages

A locked message is a whole `.mee216` file in standard base64, 64 characters per
line, between these lines:

```
-----BEGIN MEE216 MESSAGE-----
-----END MEE216 MESSAGE-----
```

## What is visible without the password

The format version, protection settings, whether a keyfile or recovery key is
used, and the padded size. Not the names, the number of files, or the contents.
