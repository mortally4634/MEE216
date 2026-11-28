MEE216 {{VERSION}} for Linux
============================

Getting started
  1. Unpack:     tar xzf MEE216-{{VERSION}}-linux-*.tar.gz
  2. Install:    cd MEE216-{{VERSION}}-linux-*/ && ./install.sh
  3. Open MEE216 from your applications menu. It appears in your web browser.
  4. When you are done, press Quit in the top right corner.

Installing is optional: ./mee216 runs from anywhere and needs no libraries.
To remove it again: ./install.sh --uninstall

Nothing is sent over the internet. The page in your browser talks only to the
program running on your own computer.

Check your download against the published checksum:

      sha256sum MEE216-{{VERSION}}-linux-*.tar.gz

Command line
  mee216 help
  On a computer without a desktop, "mee216 app --no-browser" prints a link, but
  it only works from a browser on that same computer.

Remember
  - Nobody can reset your password. Without it, or your recovery key, locked
    files stay locked forever.
  - Use a long password. Six random words are excellent.
  - Keep backups. A damaged locked file cannot be opened.
  - If the computer loses power or the program is force-closed while working,
    you may find a leftover item whose name starts with ".mee216-partial-".
    You can delete it. After an interrupted unlock it may hold unlocked data.
  - MEE216 has not had an independent security audit.
