#!/bin/sh
# Smoke-test two amd64 releases in an isolated 64-bit Wine prefix.
# Run under xvfb-run -a on a headless build machine.
set -eu
[ "$#" = 2 ] || { echo "usage: $0 OLD-setup.exe NEW-setup.exe" >&2; exit 2; }
old=$(realpath "$1")
new=$(realpath "$2")
zip=${new%-setup.exe}.zip
test -f "$zip"
tmp=$(mktemp -d)
export HOME=$tmp WINEPREFIX=$tmp/prefix WINEARCH=win64 WINEDEBUG=-all
export WINEDLLOVERRIDES='winemenubuilder.exe=d'
trap 'wineserver -k || true; rm -rf "$tmp"' EXIT
wineboot -i
winecfg -v win10
localdir=$(winepath -u "$(wine cmd /c echo %LOCALAPPDATA% | tr -d '\r')")
localdir=$(realpath "$localdir")
case "$localdir" in "$WINEPREFIX"/drive_c/*) ;; *) echo "Unexpected LOCALAPPDATA" >&2; exit 1 ;; esac
app=$localdir/Programs/Ombrine
profile="$localdir/Ombrine/User Data"
start="$localdir/../Roaming/Microsoft/Windows/Start Menu/Programs/Ombrine.lnk"
arp='HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\Ombrine'
caps='HKCU\Software\Ombrine\Capabilities\URLAssociations'
command='HKCU\Software\Classes\OmbrineURL\shell\open\command'

wine "$old" /S
test -f "$start"
test -f "$app/ombrine.exe"
mkdir -p "$profile"
echo keep > "$profile/marker"
echo keep > "$app/unrelated.txt"
wine "$new" /S
grep -qx keep "$profile/marker"
unzip -q "$zip" -d "$tmp/expected"
for file in ombrine.exe LICENSE README.md THIRD_PARTY_NOTICES.md; do
	cmp "$tmp/expected/$file" "$app/$file"
done
wine reg query "$arp" /v UninstallString | grep -F 'Uninstall.exe'
wine reg query 'HKCU\Software\RegisteredApplications' /v Ombrine | grep -F 'Software\Ombrine\Capabilities'
for scheme in http https; do
	wine reg query "$caps" /v "$scheme" | grep -F OmbrineURL
done
wine reg query "$command" /ve | grep -F 'ombrine.exe" -- "%1"'

wine "$app/Uninstall.exe" /S
# NSIS runs a temporary copy of the uninstaller in a child process.
wineserver -w
test ! -e "$start"
test ! -e "$app/ombrine.exe"
test ! -e "$app/Uninstall.exe"
grep -qx keep "$profile/marker"
grep -qx keep "$app/unrelated.txt"
for key in "$arp" "$caps" "$command"; do
	if wine reg query "$key" >/dev/null 2>&1; then
		echo "Uninstall left $key behind" >&2
		exit 1
	fi
done
echo "Windows setup smoke test passed"
