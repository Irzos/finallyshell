#!/bin/sh
# Read-only by default. --kwin prompts to select a window. --trace PATH launches the app.
set -eu
set -f
case ${1-} in
  --trace)
    [ "$#" -eq 2 ] && [ -f "$2" ] && [ -x "$2" ] || { echo 'Usage: sh diagnose-375.sh --trace /path/to/finallyshell' >&2; exit 2; }
    exe=$(readlink -f -- "$2")
    printf 'exe=%s\n' "$exe"
    echo 'Start with no existing instance. Quit from the tray when done.' >&2
    # Do not print the complete Wayland log, window titles or application output.
    WAYLAND_DEBUG=client "$exe" 2>&1 >/dev/null | LC_ALL=C awk '
      /xdg_toplevel[@#][0-9]+\.set_app_id\("/ {
          sub(/^.*\.set_app_id\("/, ""); sub(/".*$/, "")
          print "app_id=" $0; fflush(); seen=1
      }
      END {if (!seen) {print "No set_app_id seen. Check instance, startup and X11/XWayland."; exit 1}}'
    exit ;;
  --kwin|'') ;;
  *) echo 'Usage: sh diagnose-375.sh [--kwin | --trace /path/to/finallyshell]' >&2; exit 2 ;;
esac
printf 'session=%s desktop=%s GDK_BACKEND=%s\n' "${XDG_SESSION_TYPE:-?}" "${XDG_CURRENT_DESKTOP:-?}" "${GDK_BACKEND:-auto}"
for exe in "$HOME/.local/finallyshell.app/finallyshell" /opt/finallyshell/finallyshell; do
    if [ -x "$exe" ]; then printf 'installed=%s\n' "$(readlink -f "$exe")"; fi
done
data=${XDG_DATA_HOME:-$HOME/.local/share}
dirs=${XDG_DATA_DIRS:-/usr/local/share:/usr/share}
oldIFS=$IFS
IFS=:
set -- "${1-}" "$data" $dirs
IFS=$oldIFS
mode=$1
shift
found=0
for root do
    [ -n "$root" ] || continue
    entry="$root/applications/finallyshell.desktop"
    if [ -f "$entry" ]; then
        found=$((found+1))
        printf 'entry[%d]=%s\n' "$found" "$entry"
        [ -r "$entry" ] || { echo 'UNREADABLE'; continue; }
        awk '/^\[/{on=($0=="[Desktop Entry]")} on && /^(Exec|Icon|StartupWMClass|Hidden|NoDisplay)=/' "$entry"
        icon=$(awk '/^\[/{on=($0=="[Desktop Entry]")} on && /^Icon=/{print substr($0,6);exit}' "$entry")
        case "$icon" in
          /*) if [ ! -s "$icon" ] || [ ! -r "$icon" ]; then echo 'Missing/unreadable absolute icon'; fi ;;
          '') echo 'No Icon value' ;;
        esac
    fi
    for size in 256x256 512x512; do
        png="$root/icons/hicolor/$size/apps/finallyshell.png"
        if [ -s "$png" ] && [ -r "$png" ]; then printf 'hicolor=%s\n' "$png"; fi
    done
done
if [ "$found" -eq 0 ]; then echo 'No finallyshell.desktop in standard XDG applications directories'; fi
if [ "$found" -gt 1 ]; then echo 'Multiple entries: check the first for a stale override'; fi
if [ "$mode" = --kwin ]; then
    for q in qdbus6 qdbus-qt6 qdbus qdbus-qt5 /usr/lib/qt6/bin/qdbus; do
        if command -v "$q" >/dev/null 2>&1; then
            echo 'Click the Finallyshell main window.' >&2
            "$q" org.kde.KWin /KWin org.kde.KWin.queryWindowInfo |
                awk '/^(resourceClass|resourceName|desktopFile|pid):/{print; seen=1} END{if(!seen) exit 1}'
            exit
        fi
    done
    echo 'No qdbus tool. Use --trace with the actual program path.' >&2
    exit 1
fi
