# Reproducible offline go-claims CLI demo (recorded with vhs and ffmpeg).
# Regenerate from .github/assets/ with go and go-claims on PATH: vhs demo.tape
Require go-claims
Require go
Require ffmpeg

Output demo.gif

Set Shell bash
Set FontFamily "GoogleSansCode Nerd Font Mono"
Set FontSize 15
Set LineHeight 1.25
Set Padding 28
Set BorderRadius 12
Set Margin 14
Set MarginFill "#F1F3F4"
Set Width 1360
Set Height 600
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

# Act 1: Preview one claim with nested boundary steps and diagram link without writing files.
Sleep 350ms
Type "go-claims preview -run TestArchSystemBoundaries ./..."
Enter
Wait+Screen@45s /Diagrams:/
Sleep 2.8s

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
Sleep 2.8s
