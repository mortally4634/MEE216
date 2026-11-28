MEE216 {{VERSION}} for Windows
==============================

Getting started
  1. Right-click the downloaded zip file and choose "Extract All".
  2. Double-click MEE216.exe. MEE216 opens in your web browser.
  3. Choose files, make a password, press Lock.
  4. When you are done, press Quit in the top right corner.

Nothing is installed and nothing is sent over the internet. The page in your
browser talks only to the program running on your own computer.

"Windows protected your PC"
  This release is not signed with a paid publisher certificate, so Windows may
  warn you the first time. Only continue if you downloaded it from the official
  place and its SHA-256 checksum matches the published one. To check, open
  PowerShell in the download folder and run:

      Get-FileHash .\MEE216-{{VERSION}}-windows-*.zip

  Then choose "More info" and "Run anyway".

Tips
  - Drag files onto MEE216.exe to open it with them already selected.
  - The same program works from the command line: run ".\MEE216.exe help" in
    PowerShell. (On older Windows, double-clicking may flash a console window.)

Remember
  - Nobody can reset your password. Without it, or your recovery key, locked
    files stay locked forever.
  - Use a long password. Six random words are excellent.
  - Keep backups. A damaged locked file cannot be opened.
  - If the computer loses power or the program is force-closed while working,
    you may find a leftover item whose name starts with ".mee216-partial-".
    You can delete it. After an interrupted unlock it may hold unlocked data.
  - MEE216 has not had an independent security audit.
