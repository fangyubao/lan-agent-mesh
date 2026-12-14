Unicode true
RequestExecutionLevel user
ManifestDPIAware true
SetCompressor /SOLID zlib
!include "MUI2.nsh"
!include "x64.nsh"

!define PRODUCT "LAN Agent Mesh"
!define VERSION "0.4.0-preview.2"
!define KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\LANAgentMesh"
!define HOME "$LOCALAPPDATA\Programs\LAN Agent Mesh"
!define CLI "mesh-daemon-windows-amd64.exe"

Name "${PRODUCT}"
OutFile "..\dist\LAN-Agent-Mesh-${VERSION}-win-x64-Setup.exe"
InstallDir "${HOME}"
BrandingText "MeshDesk  |  ${VERSION}"
VIProductVersion "0.4.0.2"
VIAddVersionKey "ProductName" "${PRODUCT}"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "FileVersion" "0.4.0.2"
VIAddVersionKey "FileDescription" "LAN Agent Mesh Windows x64 Setup"
VIAddVersionKey "LegalCopyright" "Copyright 2026 LAN Agent Mesh contributors"

!define MUI_ICON "${NSISDIR}\Contrib\Graphics\Icons\modern-install-blue.ico"
!define MUI_UNICON "${NSISDIR}\Contrib\Graphics\Icons\modern-uninstall-blue.ico"
!define MUI_WELCOMEPAGE_TEXT "$(Welcome)"
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_RUN "$INSTDIR\MeshDesk.exe"
!define MUI_FINISHPAGE_RUN_TEXT "$(Launch)"
!define MUI_FINISHPAGE_SHOWREADME
!define MUI_FINISHPAGE_SHOWREADME_TEXT "$(DesktopLink)"
!define MUI_FINISHPAGE_SHOWREADME_FUNCTION AddDesktopLink
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "SimpChinese"
!insertmacro MUI_LANGUAGE "English"

LangString Welcome ${LANG_SIMPCHINESE} "为当前用户安装 MeshDesk、Agent 接入助手和本机服务。安装过程无需联网或管理员权限。$\r$\n$\r$\n安装位置$\r$\n$INSTDIR$\r$\n$\r$\n升级前请关闭桌面端和正在使用本机服务的 Agent，并停止后台服务。已有节点配置和配对信息会保留。"
LangString Welcome ${LANG_ENGLISH} "Install MeshDesk, MeshConnect and the local daemon for your account. No internet access or administrator rights required.$\r$\n$\r$\n$INSTDIR$\r$\n$\r$\nBefore upgrading, close MeshDesk and connected agents and stop the daemon. Your node settings and pairings are preserved."
LangString Launch ${LANG_SIMPCHINESE} "启动 MeshDesk"
LangString Launch ${LANG_ENGLISH} "Launch MeshDesk"
LangString DesktopLink ${LANG_SIMPCHINESE} "创建桌面快捷方式"
LangString DesktopLink ${LANG_ENGLISH} "Create a desktop shortcut"
LangString Requirements ${LANG_SIMPCHINESE} "需要 Windows x64 和 .NET Framework 4.8 或更高版本。"
LangString Requirements ${LANG_ENGLISH} "Windows x64 and .NET Framework 4.8 or newer are required."
LangString Busy ${LANG_SIMPCHINESE} "无法修改 $0。请先关闭 MeshDesk 和已连接的 Agent，停止本安装目录下的后台进程 ${CLI}，再重试。"
LangString Busy ${LANG_ENGLISH} "Cannot modify $0. Close MeshDesk and connected agents, stop ${CLI} in this installation folder and retry."
LangString Conflict ${LANG_SIMPCHINESE} "安装目录已包含其他文件，或与登记的路径不符。为保护原文件，操作已取消。"
LangString Conflict ${LANG_ENGLISH} "The folder contains other files or differs from the registered path. No changes were made."

Function .onInit
  SetRegView 64
  StrCpy $INSTDIR "${HOME}"
  ReadRegDWORD $0 HKLM "SOFTWARE\Microsoft\NET Framework Setup\NDP\v4\Full" "Release"
  ${IfNot} ${IsNativeAMD64}
  ${OrIf} $0 < 528040
    MessageBox MB_OK|MB_ICONSTOP "$(Requirements)" /SD IDOK
    SetErrorLevel 3
    Quit
  ${EndIf}
  ReadRegStr $0 HKCU "${KEY}" "InstallLocation"
  ${If} $0 != $INSTDIR
    ${If} $0 != ""
    ${OrIf} ${FileExists} "$INSTDIR\*.*"
      MessageBox MB_OK|MB_ICONSTOP "$(Conflict)" /SD IDOK
      SetErrorLevel 4
      Quit
    ${EndIf}
  ${EndIf}
FunctionEnd

Function un.onInit
  SetRegView 64
  ReadRegStr $0 HKCU "${KEY}" "InstallLocation"
  ${If} $0 != $INSTDIR
  ${OrIf} $INSTDIR != "${HOME}"
    MessageBox MB_OK|MB_ICONSTOP "$(Conflict)" /SD IDOK
    SetErrorLevel 4
    Quit
  ${EndIf}
FunctionEnd

; Check all three processes before changing any program. Never kill a shared daemon.
!macro CheckFile NAME
  StrCpy $0 "$INSTDIR\${NAME}"
  ${If} ${FileExists} "$0"
    ClearErrors
    FileOpen $1 "$0" a
    ${If} ${Errors}
      MessageBox MB_OK|MB_ICONSTOP "$(Busy)" /SD IDOK
      SetErrorLevel 2
      Quit
    ${EndIf}
    FileClose $1
  ${EndIf}
!macroend

!macro CheckPrograms
  !insertmacro CheckFile "MeshDesk.exe"
  !insertmacro CheckFile "MeshConnect.exe"
  !insertmacro CheckFile "${CLI}"
!macroend

Function AddDesktopLink
  ${IfNot} ${FileExists} "$DESKTOP\LAN Agent Mesh.lnk"
    CreateShortcut "$DESKTOP\LAN Agent Mesh.lnk" "$INSTDIR\MeshDesk.exe"
    ${IfNot} ${Errors}
      WriteRegDWORD HKCU "${KEY}" "DesktopShortcut" 1
    ${EndIf}
  ${EndIf}
FunctionEnd

Section
  !insertmacro CheckPrograms
  SetOutPath "$INSTDIR"
  File "..\dist\MeshDesk.exe"
  File "..\dist\MeshConnect.exe"
  File "..\dist\${CLI}"
  File "..\LICENSE"
  File "..\THIRD_PARTY_NOTICES.txt"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateShortcut "$SMPROGRAMS\LAN Agent Mesh.lnk" "$INSTDIR\MeshDesk.exe"
  WriteRegStr HKCU "${KEY}" "DisplayName" "${PRODUCT}"
  WriteRegStr HKCU "${KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${KEY}" "Publisher" "LAN Agent Mesh contributors"
  WriteRegStr HKCU "${KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${KEY}" "DisplayIcon" "$INSTDIR\MeshDesk.exe"
  WriteRegStr HKCU "${KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "${KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKCU "${KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${KEY}" "NoRepair" 1
SectionEnd

Section "Uninstall"
  !insertmacro CheckPrograms
  ReadRegDWORD $0 HKCU "${KEY}" "DesktopShortcut"
  ${If} $0 = 1
    Delete "$DESKTOP\LAN Agent Mesh.lnk"
  ${EndIf}
  Delete "$SMPROGRAMS\LAN Agent Mesh.lnk"
  Delete "$INSTDIR\MeshDesk.exe"
  Delete "$INSTDIR\MeshConnect.exe"
  Delete "$INSTDIR\${CLI}"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\THIRD_PARTY_NOTICES.txt"
  Delete "$INSTDIR\Uninstall.exe"
  DeleteRegKey HKCU "${KEY}"
  RMDir "$INSTDIR"
SectionEnd
