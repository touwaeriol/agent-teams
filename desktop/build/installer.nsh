; Included by electron-builder's NSIS installer (build/installer.nsh is picked up by name).
; Adds a "创建桌面快捷方式" page after the install directory, checked by default. electron-builder
; still creates the shortcut (createDesktopShortcut); unticking removes it on a fresh install.
; Updates and silent installs skip the page and keep whatever the user has.
!ifndef BUILD_UNINSTALLER
  !include nsDialogs.nsh
  Var desktopShortcutBox
  Var noDesktopShortcut

  !macro customPageAfterChangeDir
    Page custom desktopShortcutPage desktopShortcutPageLeave

    Function desktopShortcutPage
      ${If} ${isUpdated}
        Abort
      ${EndIf}
      !insertmacro MUI_HEADER_TEXT "$(desktopShortcutTitle)" "$(desktopShortcutText)"
      nsDialogs::Create 1018
      Pop $0
      ${NSD_CreateCheckbox} 0 0 100% 12u "$(desktopShortcutLabel)"
      Pop $desktopShortcutBox
      ${If} $noDesktopShortcut != "1"
        ${NSD_Check} $desktopShortcutBox
      ${EndIf}
      nsDialogs::Show
    FunctionEnd

    Function desktopShortcutPageLeave
      ${NSD_GetState} $desktopShortcutBox $0
      ${If} $0 == ${BST_CHECKED}
        StrCpy $noDesktopShortcut ""
      ${Else}
        StrCpy $noDesktopShortcut "1"
      ${EndIf}
    FunctionEnd
  !macroend

  LangString desktopShortcutTitle 2052 "附加选项"
  LangString desktopShortcutText 2052 "选择安装时要做的额外操作。"
  LangString desktopShortcutLabel 2052 "创建桌面快捷方式"
  LangString desktopShortcutTitle 1033 "Additional options"
  LangString desktopShortcutText 1033 "Choose what else the installer should do."
  LangString desktopShortcutLabel 1033 "Create a desktop shortcut"

  !macro customInstall
    ${IfNot} ${isUpdated}
    ${AndIf} $noDesktopShortcut == "1"
      Delete "$newDesktopLink"
    ${EndIf}
  !macroend
!endif

