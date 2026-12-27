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
echo "Windows setup test files in $tmp"
export HOME=$tmp WINEPREFIX=$tmp/prefix WINEARCH=win64 WINEDEBUG=-all
export WINEDLLOVERRIDES='winemenubuilder.exe=d;mscoree,mshtml='
trap 'wineserver -k || true' EXIT
wineboot -i
winecfg -v win10
localwin=$(wine cmd /c echo %LOCALAPPDATA% | tr -d '\r')
localdir=$(realpath "$(winepath -u "$localwin")")
case "$localdir" in "$WINEPREFIX"/drive_c/*) ;; *) echo "Unexpected LOCALAPPDATA" >&2; exit 1 ;; esac
app=$localdir/Programs/Ombrine
profile="$localdir/Ombrine/User Data"
start="$localdir/../Roaming/Microsoft/Windows/Start Menu/Programs/Ombrine.lnk"
desktop="$localdir/../../Desktop/Ombrine.lnk"
arp='HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\Ombrine'
caps='HKCU\Software\Ombrine\Capabilities'
prog='HKCU\Software\Classes\OmbrineURL'
registered='HKCU\Software\RegisteredApplications'

wine "$old" /S
test -s "$start"
test -f "$app/ombrine.exe"
test ! -e "$desktop"
mkdir -p "$profile"
echo keep > "$profile/marker"
echo keep > "$app/unrelated.txt"
# Simulate a previous desktop selection. Upgrade must recreate the link.
wine reg add "$arp" /v DesktopShortcut /t REG_DWORD /d 1 /f
: > "$desktop"
wine "$new" /S
test -s "$desktop"
test -s "$start"
grep -qx keep "$profile/marker"
unzip -q "$zip" -d "$tmp/expected"
for file in ombrine.exe LICENSE README.md THIRD_PARTY_NOTICES.md; do
	cmp "$tmp/expected/$file" "$app/$file"
done
winapp="$localwin\Programs\Ombrine"
wine reg query "$arp" /v UninstallString | grep -F "\"$winapp\Uninstall.exe\""
wine reg query "$registered" /v Ombrine | grep -F 'Software\Ombrine\Capabilities'
for scheme in http https; do
	wine reg query "$caps\URLAssociations" /v "$scheme" | grep -F OmbrineURL
done
wine reg query "$prog\shell\open\command" /ve | grep -F "\"$winapp\ombrine.exe\" -- \"%1\""
wine "$app/ombrine.exe" -headless -w 320 -h 200 -o 'C:\test.png' about:version
test -s "$WINEPREFIX/drive_c/test.png"

# NSIS uninstalls in a child process. A misplaced copy must do nothing.
echo keep > "$profile/README.md"
cp "$app/Uninstall.exe" "$profile/Uninstall.exe"
wine "$profile/Uninstall.exe" /S || true
wineserver -w
grep -qx keep "$profile/README.md"
wine reg query "$arp" /v InstallLocation | grep -F "$winapp"

wine "$app/Uninstall.exe" /S
wineserver -w
test ! -e "$start"
test ! -e "$desktop"
for file in ombrine.exe LICENSE README.md THIRD_PARTY_NOTICES.md Uninstall.exe; do
	test ! -e "$app/$file"
done
grep -qx keep "$profile/marker"
grep -qx keep "$app/unrelated.txt"
for key in "$arp" "$caps" "$prog"; do
	if wine reg query "$key" >/dev/null 2>&1; then
		echo "Uninstall left $key behind" >&2
		exit 1
	fi
done
if wine reg query "$registered" /v Ombrine >/dev/null 2>&1; then
	echo "Uninstall left Ombrine registered" >&2
	exit 1
fi

# /D must be unquoted and last, so use a path without spaces.
other=$WINEPREFIX/drive_c/Profile
mkdir "$other"
echo keep > "$other/README.md"
if wine "$new" /S '/D=C:\Profile'; then
	echo "Setup accepted a custom destination" >&2
	exit 1
fi
grep -qx keep "$other/README.md"
echo "Windows setup smoke test passed"
