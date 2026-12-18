#!/bin/sh
# Pass a trusted MyGo install.sh and matching archive, optionally a Debian package.
set -eu
[ "$#" -ge 2 ] && [ "$#" -le 3 ] || { echo 'Usage: sh repro-375.sh install.sh app.tar.gz [app.deb]' >&2; exit 2; }
[ -f "$1" ] && [ -f "$2" ] || exit 2
base=$(mktemp -d)
base=$(realpath "$base")
trap 'rm -rf -- "$base"' EXIT
trap 'exit 1' HUP INT TERM
export HOME="$base/test home" XDG_DATA_HOME="$base/share" XDG_DATA_DIRS="$base/other"
export XDG_CONFIG_HOME="$base/config" XDG_CACHE_HOME="$base/cache"
mkdir -p "$HOME" "$base/unpacked" "$XDG_DATA_DIRS"
unset FINALLYSHELL_DOWNLOAD_URL
name=finallyshell
entry="$XDG_DATA_HOME/applications/$name.desktop"
app="$HOME/.local/$name.app"
check() { grep -Fqx -- "$2" "$1" || { echo "Missing $2 in $1" >&2; exit 1; }; }
validate() { if command -v desktop-file-validate >/dev/null; then desktop-file-validate "$1"; fi; }
tar -xzf "$2" -C "$base/unpacked"
src="$base/unpacked/$name.desktop"
check "$src" "Exec=$name"
check "$src" "Icon=$name"
check "$src" "StartupWMClass=$name"
validate "$src"
test -x "$base/unpacked/$name"
test -s "$base/unpacked/$name.png"
test ! -e "$entry"
qt=
for q in qtpaths6 qtpaths-qt6 /usr/lib/qt6/bin/qtpaths /usr/lib/qt5/bin/qtpaths qtpaths; do
    if "$q" --types 2>/dev/null | grep -qx ApplicationsLocation; then qt=$q; break; fi
done
locate() { "$qt" --locate-file ApplicationsLocation "$1.desktop"; }
if [ -n "$qt" ]; then
    if locate "$name" >/dev/null; then echo 'Unexpected desktop registration' >&2; exit 1; fi
fi
echo 'PASS  archive has local files only, no XDG registration'
sh "$1" "$2"
check "$entry" "Exec=\"$app/$name\""
check "$entry" "Icon=$app/$name.png"
check "$entry" "StartupWMClass=$name"
validate "$entry"
test -x "$app/$name"
cmp "$app/$name.png" "$base/unpacked/$name.png"
echo 'PASS  install.sh registered the matching ID and absolute PNG path'
if [ -n "$qt" ]; then
    test "$(locate "$name")" = "$entry"
    if locate FinallyShell >/dev/null; then echo 'Case-insensitive lookup' >&2; exit 1; fi
    mkdir -p "$XDG_DATA_DIRS/applications"
    cp "$src" "$XDG_DATA_DIRS/applications/$name.desktop"
    test "$(locate "$name")" = "$entry"
    mv "$entry" "$base/saved-entry"
    test "$(locate "$name")" = "$XDG_DATA_DIRS/applications/$name.desktop"
    echo 'PASS  Qt lookup is case sensitive and user entry wins over system entry'
else
    echo 'SKIP  qtpaths not available'
fi
if [ "$#" -eq 3 ]; then
    dpkg-deb -x "$3" "$base/deb"
    share="$base/deb/usr/share"
    deb="$share/applications/$name.desktop"
    check "$deb" "Exec=/opt/$name/$name"
    check "$deb" "Icon=$name"
    check "$deb" "StartupWMClass=$name"
    validate "$deb"
    test -x "$base/deb/opt/$name/$name"
    for size in 256x256 512x512; do test -s "$share/icons/hicolor/$size/apps/$name.png"; done
    echo 'PASS  Debian package contains the desktop entry and both theme icons'
fi
