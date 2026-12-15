; Installer for ComputerCleaner (NSIS 3).
;
;   makensis -DVERSION=1.1.0 installer/ComputerCleaner.nsi
;
; Expects dist/ComputerCleaner.exe to exist and writes
; dist/ComputerCleaner-Setup.exe. On Windows, write /DVERSION=... instead.
;
; The app is installed for the current user only, so no administrator rights
; are needed to install, update or remove it.

Unicode True
!include "MUI2.nsh"
!include "FileFunc.nsh"

!ifndef VERSION
  !define VERSION "0.0.0"
!endif
!define APP "ComputerCleaner"
; makensis works from the folder of this script, so ".." is the project root.
!define ROOT ".."
!define UNINSTALL_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP}"

Name "${APP}"
OutFile "${ROOT}\dist\${APP}-Setup.exe"
InstallDir "$LOCALAPPDATA\Programs\${APP}"
InstallDirRegKey HKCU "Software\${APP}" "InstallDir"
RequestExecutionLevel user
ManifestDPIAware true
SetCompressor /SOLID lzma
BrandingText "${APP} ${VERSION}"

!define MUI_ICON "${ROOT}\assets\icon.ico"
!define MUI_UNICON "${ROOT}\assets\icon.ico"
!define MUI_WELCOMEFINISHPAGE_BITMAP "${ROOT}\assets\installer-side.bmp"
!define MUI_WELCOMEPAGE_TEXT "Hiermee installeer je ${APP} ${VERSION} voor je eigen gebruikersaccount. Daar zijn geen administratorrechten voor nodig.$\r$\n$\r$\nKlik op Volgende om verder te gaan."
!define MUI_ABORTWARNING
!define MUI_COMPONENTSPAGE_NODESC
!define MUI_FINISHPAGE_RUN "$INSTDIR\${APP}.exe"
!define MUI_FINISHPAGE_RUN_TEXT "${APP} nu starten"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "Dutch"

VIProductVersion "${VERSION}.0"
VIAddVersionKey /LANG=${LANG_DUTCH} "ProductName" "${APP}"
VIAddVersionKey /LANG=${LANG_DUTCH} "FileDescription" "${APP} installatie"
VIAddVersionKey /LANG=${LANG_DUTCH} "FileVersion" "${VERSION}"
VIAddVersionKey /LANG=${LANG_DUTCH} "ProductVersion" "${VERSION}"
VIAddVersionKey /LANG=${LANG_DUTCH} "LegalCopyright" ""

; Files of a running app cannot be replaced or removed, so ask the user to
; close it first. The app's window has the class "webview".
!macro WaitUntilClosed
  IfSilent closed
  check:
    FindWindow $0 "webview" "${APP}"
    IntCmp $0 0 closed
    MessageBox MB_OKCANCEL|MB_ICONEXCLAMATION "${APP} is nog geopend.$\r$\n$\r$\nSluit de app en klik daarna op OK." IDOK check
    Abort
  closed:
!macroend

Section "${APP}" SecApp
  SectionIn RO
  !insertmacro WaitUntilClosed

  SetOutPath "$INSTDIR"
  File "/oname=${APP}.exe" "${ROOT}\dist\${APP}.exe"
  File "/oname=${APP}.ico" "${ROOT}\assets\icon.ico"
  WriteUninstaller "$INSTDIR\Uninstall.exe"

  CreateShortcut "$SMPROGRAMS\${APP}.lnk" "$INSTDIR\${APP}.exe" "" "$INSTDIR\${APP}.ico"

  WriteRegStr HKCU "Software\${APP}" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayName" "${APP}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayIcon" "$INSTDIR\${APP}.ico"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "${UNINSTALL_KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoRepair" 1
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "EstimatedSize" "$0"
SectionEnd

Section "Snelkoppeling op het bureaublad" SecDesktop
  CreateShortcut "$DESKTOP\${APP}.lnk" "$INSTDIR\${APP}.exe" "" "$INSTDIR\${APP}.ico"
SectionEnd

Section "Uninstall"
  !insertmacro WaitUntilClosed

  Delete "$INSTDIR\${APP}.exe"
  Delete "$INSTDIR\${APP}.ico"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"

  Delete "$SMPROGRAMS\${APP}.lnk"
  Delete "$DESKTOP\${APP}.lnk"

  ; The app's own settings folder (its WebView2 profile). Nothing the user
  ; made is kept there.
  StrCmp "$LOCALAPPDATA" "" +2
    RMDir /r "$LOCALAPPDATA\${APP}"

  DeleteRegKey HKCU "${UNINSTALL_KEY}"
  DeleteRegKey HKCU "Software\${APP}"
SectionEnd
