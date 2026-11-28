#!/bin/sh
# Installs MEE216 for the current user only. No administrator rights needed.
#   ./install.sh               install
#   ./install.sh --uninstall   remove (your locked files are not touched)
set -eu

here=$(cd "$(dirname "$0")" && pwd)
data="${XDG_DATA_HOME:-$HOME/.local/share}"
bin="$HOME/.local/bin"
desktop="$data/applications/mee216.desktop"
mime="$data/mime/packages/mee216.xml"
icon="$data/icons/hicolor/256x256/apps/mee216.png"

refresh() {
  if command -v update-mime-database >/dev/null 2>&1; then
    update-mime-database "$data/mime" >/dev/null 2>&1 || true
  fi
  if command -v update-desktop-database >/dev/null 2>&1; then
    update-desktop-database "$data/applications" >/dev/null 2>&1 || true
  fi
}

case "${1:-}" in
  --uninstall)
    rm -f "$bin/mee216" "$desktop" "$mime" "$icon"
    refresh
    echo "MEE216 has been removed. Your locked files were not touched."
    exit 0
    ;;
  "") ;;
  *)
    echo "Usage: $0 [--uninstall]" >&2
    exit 2
    ;;
esac

mkdir -p "$bin" "$(dirname "$desktop")" "$(dirname "$mime")" "$(dirname "$icon")"
cp "$here/mee216" "$bin/mee216.new"
chmod 755 "$bin/mee216.new"
mv "$bin/mee216.new" "$bin/mee216"
cp "$here/mee216.png" "$icon"

cat >"$desktop" <<EOF
[Desktop Entry]
Type=Application
Name=MEE216
Comment=Lock files with 16 layers of encryption
Exec="$bin/mee216" %F
Icon=$icon
Terminal=false
Categories=Utility;Security;
MimeType=application/x-mee216;
EOF

cat >"$mime" <<'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<mime-info xmlns="http://www.freedesktop.org/standards/shared-mime-info">
  <mime-type type="application/x-mee216">
    <comment>MEE216 locked file</comment>
    <glob pattern="*.mee216"/>
  </mime-type>
</mime-info>
EOF

refresh
echo "MEE216 is installed. Find it in your applications menu, or run: $bin/mee216"
case ":$PATH:" in
  *":$bin:"*) ;;
  *) echo "Tip: add $bin to your PATH to type just \"mee216\"." ;;
esac
