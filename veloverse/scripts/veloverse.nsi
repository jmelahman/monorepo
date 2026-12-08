; Veloverse Windows Installer (NSIS web-bootstrapper wrapping the static Go launcher).
; Installs veloverse.exe (~7.5 MB), downloads & verifies the <1.8 GiB split Windows game parts
; (hybrid Ed25519 + ML-DSA-65 + SHA-256), installs VC++ prerequisites, and registers Start Menu,
; Desktop, and Add/Remove Programs entries.
;
; Build on Windows or Linux:
;   makensis -DLAUNCHER_EXE=/path/to/veloverse-windows-x86_64.exe -DVERSION=1.0.0 scripts/veloverse.nsi
!include "MUI2.nsh"

!ifndef VERSION
  !define VERSION "1.0.0"
!endif
!ifndef LAUNCHER_EXE
  !define LAUNCHER_EXE "..\out\veloverse-windows-x86_64.exe"
!endif
!ifndef ICON
  ; The logo (docs/favicon.svg, made by scripts/make_icons.sh), as the game's exe uses it.
  !define ICON "../Veloverse/Build/Windows/Application.ico" ; makensis works from the script's folder
!endif
!ifndef OUT_FILE
  !define OUT_FILE "Veloverse-Setup-${VERSION}.exe"
!endif

Name "Veloverse ${VERSION}"
OutFile "${OUT_FILE}"
Unicode True
InstallDir "$LOCALAPPDATA\Programs\Veloverse"
InstallDirRegKey HKCU "Software\Veloverse" "InstallDir"
RequestExecutionLevel user
SetCompressor /SOLID lzma

!define MUI_ABORTWARNING
!define MUI_ICON "${ICON}"
!define MUI_UNICON "${ICON}"
!define MUI_WELCOMEPAGE_TITLE "Welcome to Veloverse"
!define MUI_WELCOMEPAGE_TEXT "A world built to ride.$\r$\n$\r$\nSetup will download, verify, and install Veloverse ${VERSION} on your computer."
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_TITLE "Veloverse is ready to ride"
!define MUI_FINISHPAGE_RUN "$INSTDIR\veloverse.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Launch Veloverse"
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Section "Veloverse" SecMain
  SetOutPath "$INSTDIR"
  File "/oname=veloverse.exe" "${LAUNCHER_EXE}"

  ; Download, verify (Ed25519 + ML-DSA-65 + SHA-256), and extract the latest Windows build.
  ; veloverse.exe is built as a Windows GUI app (-H=windowsgui) and displays a branded dark-mode
  ; progress dialog (no terminal window). Exit code 2 means the user clicked Cancel.
  DetailPrint "Downloading and verifying Veloverse ${VERSION}..."
  ExecWait '"$INSTDIR\veloverse.exe" --install --dir "$INSTDIR\."' $0
  IntCmp $0 0 +2
    Abort

  ; Epic's prerequisites (VC++ runtime), staged by BuildCookRun -prereqs inside versions/<ver>.
  ; Use ExecShellWait "runas" so Windows prompts for UAC elevation when needed.
  IfFileExists "$INSTDIR\versions\${VERSION}\Engine\Extras\Redist\en-us\UEPrereqSetup_x64.exe" 0 +2
    ExecShellWait "runas" "$INSTDIR\versions\${VERSION}\Engine\Extras\Redist\en-us\UEPrereqSetup_x64.exe" "/quiet /norestart"

  WriteRegStr HKCU "Software\Veloverse" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\Veloverse" "DisplayName" "Veloverse"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\Veloverse" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\Veloverse" "DisplayIcon" '"$INSTDIR\veloverse.exe",0'
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\Veloverse" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteUninstaller "$INSTDIR\Uninstall.exe"

  CreateDirectory "$SMPROGRAMS\Veloverse"
  CreateShortcut "$SMPROGRAMS\Veloverse\Veloverse.lnk" "$INSTDIR\veloverse.exe"
  CreateShortcut "$SMPROGRAMS\Veloverse\Uninstall Veloverse.lnk" "$INSTDIR\Uninstall.exe"
  CreateShortcut "$DESKTOP\Veloverse.lnk" "$INSTDIR\veloverse.exe"
SectionEnd

Section "Uninstall"
  Delete "$DESKTOP\Veloverse.lnk"
  RMDir /r "$SMPROGRAMS\Veloverse"
  ; Remove only known Veloverse files/folders so picking a shared folder like D:\Games is safe.
  RMDir /r "$INSTDIR\versions"
  RMDir /r "$INSTDIR\.download"
  Delete "$INSTDIR\veloverse.exe"
  Delete "$INSTDIR\current.txt"
  Delete "$INSTDIR\previous.txt"
  Delete "$INSTDIR\.install.lock"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
  DeleteRegKey HKCU "Software\Veloverse"
  DeleteRegKey HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\Veloverse"
SectionEnd
