; Included by electron-builder's NSIS installer (build/installer.nsh is picked up automatically).
;
; Adds a "create a desktop shortcut" checkbox, checked by default, on its own page after the
; installation directory. electron-builder creates the shortcut itself (createDesktopShortcut:
; true, so the uninstaller still removes it); when the box is unchecked, customInstall deletes
; it again. Updates run silently (--updated /S) and never show the page, so they never delete
; the shortcut: electron-builder keeps the user's choice on updates by itself (KeepShortcuts),
; it does not recreate a deleted shortcut.

!include nsDialogs.nsh
!include LogicLib.nsh

; Everything is installer-only: the uninstaller build includes this file too, and NSIS
; warnings (an unused variable) fail the build.
!ifndef BUILD_UNINSTALLER
  Var atNoDesktopShortcut  ; "1" once the box is unchecked; empty (silent installs, updates) = keep
  Var atDesktopCheckbox
  Var atTextTitle
  Var atTextSubtitle
  Var atTextCheckbox

  ; The page's functions live in the macro: it is expanded with the other pages, after MUI is
  ; included (MUI_HEADER_TEXT does not exist yet where this file is included).
  !macro customPageAfterChangeDir
    ; Texts follow the Windows display language: the installer itself only ships English.
    Function atPickTexts
      System::Call 'kernel32::GetUserDefaultUILanguage() i .r0'
      IntOp $0 $0 & 0x3FF ; primary language id
      ${If} $0 = 0x04 ; Chinese
        StrCpy $atTextTitle "快捷方式"
        StrCpy $atTextSubtitle "选择是否在桌面上放一个 Agent Teams 图标。"
        StrCpy $atTextCheckbox "创建桌面快捷方式"
      ${ElseIf} $0 = 0x11 ; Japanese
        StrCpy $atTextTitle "ショートカット"
        StrCpy $atTextSubtitle "デスクトップに Agent Teams のアイコンを置くかどうかを選びます。"
        StrCpy $atTextCheckbox "デスクトップにショートカットを作成する"
      ${ElseIf} $0 = 0x12 ; Korean
        StrCpy $atTextTitle "바로 가기"
        StrCpy $atTextSubtitle "바탕 화면에 Agent Teams 아이콘을 둘지 선택하세요."
        StrCpy $atTextCheckbox "바탕 화면에 바로 가기 만들기"
      ${Else}
        StrCpy $atTextTitle "Shortcuts"
        StrCpy $atTextSubtitle "Choose whether to put an Agent Teams icon on your desktop."
        StrCpy $atTextCheckbox "Create a desktop shortcut"
      ${EndIf}
    FunctionEnd

    Function atShortcutPageCreate
      Call atPickTexts
      !insertmacro MUI_HEADER_TEXT "$atTextTitle" "$atTextSubtitle"
      nsDialogs::Create 1018
      Pop $0
      ${If} $0 == error
        Abort
      ${EndIf}
      ${NSD_CreateCheckbox} 0 0 100% 12u "$atTextCheckbox"
      Pop $atDesktopCheckbox
      ${If} $atNoDesktopShortcut != "1"
        ${NSD_Check} $atDesktopCheckbox
      ${EndIf}
      nsDialogs::Show
    FunctionEnd

    Function atShortcutPageLeave
      ${NSD_GetState} $atDesktopCheckbox $0
      ${If} $0 == ${BST_CHECKED}
        StrCpy $atNoDesktopShortcut ""
      ${Else}
        StrCpy $atNoDesktopShortcut "1"
      ${EndIf}
    FunctionEnd

    Page custom atShortcutPageCreate atShortcutPageLeave
  !macroend

  !macro customInstall
    ${If} $atNoDesktopShortcut == "1"
      WinShell::UninstShortcut "$newDesktopLink"
      Delete "$newDesktopLink"
      System::Call 'Shell32::SHChangeNotify(i 0x8000000, i 0, i 0, i 0)'
    ${EndIf}
  !macroend
!endif
