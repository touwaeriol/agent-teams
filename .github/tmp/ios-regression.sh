#!/usr/bin/env bash
# Temporary: iOS 27 simulator regression for the app. $1 = App.app, $2 = output dir.
set -u
app=$1 out=$2; mkdir -p "$out"
rt=com.apple.CoreSimulator.SimRuntime.iOS-27-2
udid=$(xcrun simctl create reg com.apple.CoreSimulator.SimDeviceType.iPhone-18-Pro "$rt")
echo "UDID=$udid"
xcrun simctl boot "$udid" && xcrun simctl bootstatus "$udid" >/dev/null
xcrun simctl spawn "$udid" defaults write -g AppleLanguages -array zh-Hans
xcrun simctl spawn "$udid" defaults write -g AppleLocale -string zh_CN
xcrun simctl spawn "$udid" defaults write com.apple.keyboard.preferences DidShowContinuousPathIntroduction -bool true
xcrun simctl spawn "$udid" defaults write com.apple.Preferences DidShowContinuousPathIntroduction -bool true
xcrun simctl shutdown "$udid"
defaults write com.apple.iphonesimulator ConnectHardwareKeyboard -bool false
defaults write com.apple.iphonesimulator ShowChrome -bool false
xcrun simctl boot "$udid" && xcrun simctl bootstatus "$udid" >/dev/null
open -a Simulator --args -CurrentDeviceUDID "$udid"; sleep 10
osascript -e 'tell application "Simulator" to activate'
xcrun simctl install "$udid" "$app"

n=0
shot() { n=$((n+1)); xcrun simctl io "$udid" screenshot "$out/$(printf %02d $n)-$1.png" >/dev/null 2>&1; echo "shot $n $1"; }
geom() {
  read -r wx wy ww wh < <(osascript -e 'tell application "System Events" to tell process "Simulator" to get {position, size} of window 1' | tr -d ',')
  W=$(( $(sips -g pixelWidth "$1" | awk '/pixelWidth/{print $2}') / 3 ))
  H=$(( $(sips -g pixelHeight "$1" | awk '/pixelHeight/{print $2}') / 3 ))
  echo "window $wx $wy $ww $wh screen ${W}x${H} pt"
}
# Device point → macOS screen point (bezel hidden: window = title bar + screen).
at() { python3 -c "import sys; wx,wy,ww,wh,W,H,px,py=map(float,sys.argv[1:]); s=ww/W; print(f'{round(wx+px*s)},{round(wy+wh-H*s+py*s)}')" "$wx" "$wy" "$ww" "$wh" "$W" "$H" "$1" "$2"; }
tap() { cliclick "c:$(at "$1" "$2")"; sleep "${3:-1}"; }
drag() { # x y1 y2 name: holds the finger at y2 while the screenshot is taken
  cliclick "dd:$(at "$1" "$2")" "w:100" "dm:$(at "$1" $(( ($2+$3)/2 )))" "w:100" "dm:$(at "$1" "$3")" "w:400"
  shot "$4-dragging"; cliclick "du:$(at "$1" "$3")"; sleep 1; shot "$4-released"
}
typ() {  # one character at a time: a burst of keystrokes loses some
  osascript -e 'on run argv' -e 'tell application "System Events" to tell process "Simulator" to set frontmost to true' \
    -e 'repeat with c in characters of (item 1 of argv)' -e 'tell application "System Events" to keystroke c' -e 'delay 0.08' -e 'end repeat' -e 'end run' "$1"
  sleep 1
}
key() { cliclick "kp:$1"; sleep "${2:-1}"; }

xcrun simctl launch "$udid" ai.prophey.agentteams; sleep 10
shot connect-keyboard
geom "$out/01-connect-keyboard.png"
for try in 1 2 3; do  # keystrokes only land while Simulator is frontmost
  osascript -e 'tell application "Simulator" to activate'; sleep 1
  tap 201 339; typ "http://127.0.0.1:3400"; shot "connect-typed-$try"; tap 201 423 2
  for i in $(seq 20); do grep -q '/api/' "$SHIM_LOG" && break 2; sleep 1; done
done
sleep 6; shot projects
# The whole page must not move (#134): drag the header down and the tab bar up, finger held for the shot.
drag 200 150 500 bounce-header
drag 200 812 500 bounce-tabbar
# Keyboard: project search, then a conversation's composer.
tap 201 189 2; shot search-keyboard
typ "agent"; shot search-typed
tap 60 144 2; shot search-dismissed
tap 150 386 4; shot conversation
drag 200 600 800 bounce-conversation
tap 180 735 2; shot composer-keyboard
typ "hello"; shot composer-typed
tap 40 91 3; shot back
# 收件箱 → 开启通知 (#135): the system permission alert.
tap 201 813 3; shot inbox
tap 370 91 4; shot push-alert
tap 275 496 6; shot push-allowed
# 我的
tap 335 813 3; shot me
