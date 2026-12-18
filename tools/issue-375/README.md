# KDE Wayland window icons (issue 375)

Run from the repository root on Linux. The checks below reproduce application
ID and desktop entry lookup conditions. The title bar and taskbar still need
verification on a KDE Plasma Wayland desktop.

## Check an installed copy

With Finallyshell open, run the following command and click the main window.

```sh
sh tools/issue-375/diagnose-375.sh --kwin
```

Check the first matching desktop entry, its Icon value and KWin's desktopFile.
A user entry may shadow a system entry. To see the actual Wayland ID, quit
all instances, including the tray icon, then run the command below with the
actual executable path. Quit the app when done.

```sh
sh tools/issue-375/diagnose-375.sh --trace /opt/finallyshell/finallyshell
```

Record the installation method, Plasma version and whether the menu, title
bar and taskbar show the correct icon. Redact sensitive paths and Exec arguments
before sharing output.

## Reproduce without a desktop

```sh
python3 tools/issue-375/gtk-probe.py
python3 tools/issue-375/fixture-375.py /path/to/mygo-v0.11.1
```

The first check uses cc and GTK 3 with a private Wayland socket. It mirrors
MyGo's naming logic in a small C client. A symlink preserves the original
ID while renaming the executable changes it. The expected default ID is
`finallyshell`, matching `finallyshell.desktop`.

The second check runs the local archive installation logic from the pinned
MyGo source with a stub executable and the project icon. Run as a regular
user. It checks registration in a temporary home and uses qtpaths when
available to check desktop lookup and precedence.

To test trusted release files instead, pass the matching installer, archive
and optional Debian package. This executes the installer with temporary HOME
and XDG directories. It only extracts the Debian package.

```sh
sh tools/issue-375/repro-375.sh ./install.sh ./app.tar.gz ./app.deb
```
