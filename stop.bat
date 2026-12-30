@echo off
chcp 65001 >nul
powershell -NoProfile -Command "Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -like '*codex-overlay-hider*hider.py*' } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force; Write-Host ('已停止 PID=' + $_.ProcessId) }"
"D:\Python\python.exe" "%~dp0hider.py" --restore
timeout /t 2 >nul
