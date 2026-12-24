# Reproducible offline go-claims CLI demo (recorded with vhs 2.0.0 and ffmpeg 9.1.0).
# Regenerate from docs/assets/ with go and go-claims on PATH: mise x vhs@2.0.0 ffmpeg@9.1.0 -- vhs demo.tape
Require go-claims
Require go
Require ffmpeg

Output demo.gif

Set Shell bash
Set FontFamily "GoogleSansCode Nerd Font Mono"
Set FontSize 18
Set LineHeight 1.25
Set Padding 28
Set BorderRadius 12
Set Margin 14
Set MarginFill "#F1F3F4"
Set Width 1140
Set Height 580
Set TypingSpeed 32ms
Set Framerate 15
Set CursorBlink false

Source theme.tape

# Run from the repository root so preview and check inspect the dogfood claims suite.
Hide
Type@0ms `cd ../.. && clear && printf '__REA''DY__\n'`
Enter
Wait+Screen@10s /__READY__/
Type@0ms "clear"
Enter
Sleep 300ms
Show

# Act 1: Preview one claim in Markdown without writing files.
Sleep 350ms
Type "go-claims preview -run TestLifeStepsAndNestedRecording . | tail -n 14"
Enter
Wait+Screen@45s /Verify nested steps/
Sleep 2.6s

# Act 2: Verify committed claims match test execution with zero drift.
Hide
Type@0ms "clear"
Enter
Sleep 350ms
Show

Sleep 350ms
Type "go-claims check ./..."
Enter
Wait+Screen@45s /verified/
Sleep 2.6s
