MEE216 {{VERSION}} for macOS 13 or later (Apple silicon and Intel)
==============================================================

Getting started
  1. Double-click the downloaded zip file to unpack it.
  2. Drag MEE216 into your Applications folder.
  3. Open it. MEE216 appears in your web browser.
  4. When you are done, press Quit in the top right corner.

Nothing is sent over the internet. The page in your browser talks only to the
program running on your own Mac.

"Apple could not verify..."
  This release is not signed with a paid Apple developer certificate, so macOS
  blocks it the first time. Only continue if you downloaded it from the official
  place and its SHA-256 checksum matches the published one. To check:

      shasum -a 256 MEE216-{{VERSION}}-macos-universal.zip

  Then try to open MEE216 once, go to System Settings > Privacy & Security,
  scroll down and choose "Open Anyway".

If macOS asks whether MEE216 may access your Desktop, Documents or Downloads,
allow the ones holding files you want to lock or unlock.

Command line
  /Applications/MEE216.app/Contents/MacOS/MEE216 help

Remember
  - Nobody can reset your password. Without it, or your recovery key, locked
    files stay locked forever.
  - Use a long password. Six random words are excellent.
  - Keep backups. A damaged locked file cannot be opened.
  - If the computer loses power or the program is force-closed while working,
    you may find a leftover item whose name starts with ".mee216-partial-".
    You can delete it. After an interrupted unlock it may hold unlocked data.
  - MEE216 has not had an independent security audit.
