; Built by release.sh from the same files as the portable ZIP.
Unicode true
!include "MUI2.nsh"
!include "x64.nsh"
!include "WinVer.nsh"
!include "Sections.nsh"

Name "Ombrine ${VERSION} (x64)"
OutFile "${OUTPUT}"
RequestExecutionLevel user
ManifestSupportedOS all
!define APPDIR "$LOCALAPPDATA\Programs\Ombrine"
InstallDir "${APPDIR}"
SetCompressor /SOLID lzma
AllowSkipFiles off

!define MUI_ICON "${STAGE}/Ombrine.ico"
!define MUI_UNICON "${STAGE}/Ombrine.ico"
!define MUI_COMPONENTSPAGE_SMALLDESC
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

!define ARP "Software\Microsoft\Windows\CurrentVersion\Uninstall\Ombrine"
!define CAPS "Software\Ombrine\Capabilities"
!define PROG "Software\Classes\OmbrineURL"
!define EXE "$INSTDIR\ombrine.exe"

Section "Ombrine" Core
  SectionIn RO
  ClearErrors
  SetOutPath "$INSTDIR"
  File "${STAGE}/ombrine.exe"
  File "${STAGE}/LICENSE"
  File "${STAGE}/README.md"
  File "${STAGE}/THIRD_PARTY_NOTICES.md"
  SetOutPath "$INSTDIR\fonts"
  File "${STAGE}/fonts/Noto-COLRv1.ttf"
  File "${STAGE}/fonts/OFL.txt"
  SetOutPath "$INSTDIR"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateShortcut "$SMPROGRAMS\Ombrine.lnk" "${EXE}"

  WriteRegStr HKCU "${ARP}" "DisplayName" "Ombrine"
  WriteRegStr HKCU "${ARP}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${ARP}" "DisplayIcon" '"${EXE}",0'
  WriteRegStr HKCU "${ARP}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${ARP}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegDWORD HKCU "${ARP}" "NoModify" 1
  WriteRegDWORD HKCU "${ARP}" "NoRepair" 1

  ; Advertise HTTP(S) in Default apps. Windows owns the user's choice.
  WriteRegStr HKCU "${PROG}" "" "Ombrine URL"
  WriteRegStr HKCU "${PROG}" "URL Protocol" ""
  WriteRegStr HKCU "${PROG}\DefaultIcon" "" '"${EXE}",0'
  WriteRegStr HKCU "${PROG}\shell\open\command" "" '"${EXE}" -- "%1"'
  WriteRegStr HKCU "${CAPS}" "ApplicationName" "Ombrine"
  WriteRegStr HKCU "${CAPS}" "ApplicationDescription" "Ombrine web browser"
  WriteRegStr HKCU "${CAPS}" "ApplicationIcon" '"${EXE}",0'
  WriteRegStr HKCU "${CAPS}\URLAssociations" "http" "OmbrineURL"
  WriteRegStr HKCU "${CAPS}\URLAssociations" "https" "OmbrineURL"
  WriteRegStr HKCU "Software\RegisteredApplications" "Ombrine" "${CAPS}"
  IfErrors 0 +2
    Abort "Could not finish registering Ombrine."
SectionEnd

Section /o "Desktop shortcut" Desktop
  ClearErrors
  CreateShortcut "$DESKTOP\Ombrine.lnk" "${EXE}"
  ${If} ${Errors}
    Abort "Could not create the desktop shortcut."
  ${EndIf}
  WriteRegDWORD HKCU "${ARP}" "DesktopShortcut" 1
  ${If} ${Errors}
    Abort "Could not record the desktop shortcut."
  ${EndIf}
SectionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${Core} "Install for your account and add Ombrine to the Start menu. Close Ombrine before upgrading."
  !insertmacro MUI_DESCRIPTION_TEXT ${Desktop} "Add an Ombrine shortcut to your desktop."
!insertmacro MUI_FUNCTION_DESCRIPTION_END

Function .onInit
  ${Unless} ${AtLeastWin10}
    MessageBox MB_OK|MB_ICONSTOP "Ombrine requires Windows 10 or later." /SD IDOK
    Abort
  ${EndUnless}
  ${Unless} ${IsNativeAMD64}
    MessageBox MB_OK|MB_ICONSTOP "This installer requires an Intel or AMD x64 PC. On ARM PCs, download the Windows arm64 ZIP." /SD IDOK
    Abort
  ${EndUnless}
  ; /D works even without a directory page. Keep setup out of user data.
  ${If} $LOCALAPPDATA == ""
  ${OrIf} $INSTDIR != "${APPDIR}"
    MessageBox MB_OK|MB_ICONSTOP "Run setup without a custom installation path." /SD IDOK
    SetErrorLevel 2
    Abort
  ${EndIf}
  ; Check the longest installed name before extracting any files.
  StrLen $0 "$INSTDIR\THIRD_PARTY_NOTICES.md"
  StrLen $1 "$SMPROGRAMS\Ombrine.lnk"
  ${If} $0 >= 260
  ${OrIf} $1 >= 260
  ${OrIf} $SMPROGRAMS == ""
    MessageBox MB_OK|MB_ICONSTOP "Setup needs shorter local and Start menu paths. Use the portable ZIP instead." /SD IDOK
    SetErrorLevel 2
    Abort
  ${EndIf}
  SetRegView 64
  ReadRegDWORD $0 HKCU "${ARP}" "DesktopShortcut"
  ${If} $0 == 1
  ${AndIf} ${FileExists} "$DESKTOP\Ombrine.lnk"
    !insertmacro SelectSection ${Desktop}
  ${EndIf}
FunctionEnd

Section -Finish
  ${Unless} ${SectionIsSelected} ${Desktop}
    ReadRegDWORD $0 HKCU "${ARP}" "DesktopShortcut"
    ${If} $0 == 1
      Delete "$DESKTOP\Ombrine.lnk"
      DeleteRegValue HKCU "${ARP}" "DesktopShortcut"
    ${EndIf}
  ${EndUnless}
SectionEnd

Function un.onInit
  ; A copied uninstaller must not delete files beside the copy.
  ${If} $LOCALAPPDATA == ""
  ${OrIf} $INSTDIR != "${APPDIR}"
    MessageBox MB_OK|MB_ICONSTOP "Run the uninstaller from the Ombrine installation folder." /SD IDOK
    SetErrorLevel 2
    Abort
  ${EndIf}
FunctionEnd

Section "Uninstall"
  SetRegView 64
  ClearErrors
  Delete "${EXE}"
  ${If} ${Errors}
    MessageBox MB_OK|MB_ICONSTOP "Close Ombrine and run the uninstaller again." /SD IDOK
    Abort
  ${EndIf}
  Delete "$SMPROGRAMS\Ombrine.lnk"
  ReadRegDWORD $0 HKCU "${ARP}" "DesktopShortcut"
  ${If} $0 == 1
    Delete "$DESKTOP\Ombrine.lnk"
  ${EndIf}
  DeleteRegValue HKCU "Software\RegisteredApplications" "Ombrine"
  DeleteRegKey HKCU "${CAPS}"
  DeleteRegKey /ifempty HKCU "Software\Ombrine"
  DeleteRegKey HKCU "${PROG}"
  DeleteRegKey HKCU "${ARP}"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\README.md"
  Delete "$INSTDIR\THIRD_PARTY_NOTICES.md"
  Delete "$INSTDIR\fonts\Noto-COLRv1.ttf"
  Delete "$INSTDIR\fonts\OFL.txt"
  RMDir "$INSTDIR\fonts"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd
