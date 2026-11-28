# Security

## Status

MEE216 has **not had an independent security audit**. It is built from
established, published algorithms, but the way they are combined and the program
around them have only been checked by its own automated tests and development
review. Do not describe it as audited, certified or uncrackable.

## What it is designed to withstand

| Threat | Defence |
|---|---|
| Someone obtains a locked file | 16 layers with independent keys. The practical attack is guessing the password, made costly by Argon2id. |
| Someone changes, cuts or extends a locked file | Every layer authenticates; nothing is released unless the whole file checks out. |
| A hostile locked file from a stranger | Archive paths are confined to a temporary folder, links are refused, resource use is capped. |
| A website attacking the local window | Loopback only, exact Host and Origin checks, a random session token, single-use launch codes, a strict content security policy. |
| Loss of data during an operation | Nothing is overwritten; originals are deleted only on request, after the locked copy is read back and compared. |

## What it cannot protect against

- Malware, a compromised operating system, or someone watching you type.
- A weak, reused or disclosed password or recovery key.
- Traces of originals left on the disk (particularly SSDs), in backups, cloud
  sync, thumbnails or recent-file lists.
- Passwords remaining in memory or swap. MEE216 clears what it can, but the Go
  runtime does not guarantee that copies are erased.
- Another person with access to your user account. For example, on shared Linux
  and macOS systems the single-use launch link is briefly visible in the process
  list while the browser starts.
- Browser extensions that can read pages you view, including the MEE216 window.
- An interrupted unlock (power cut or forced exit) leaving partly unlocked data
  in a `.mee216-partial-*` folder.

## Honest notes on the design

- Sixteen layers use **four** ciphers, four times each. The layers give a margin
  if one algorithm is ever broken; they do not make a guessed password any safer.
- XChaCha20 and XSalsa20 are closely related designs.
- Go's Twofish package is marked deprecated by its authors as a legacy,
  unoptimised cipher, and it uses key-dependent table lookups that are not
  constant-time. It is one of four ciphers, each layer with its own key, so a
  weakness in it does not expose data protected by the others.

## Reporting a problem

Please report security problems privately to the maintainer (for a GitHub
repository, use "Report a vulnerability" under the Security tab) rather than in a
public issue.
