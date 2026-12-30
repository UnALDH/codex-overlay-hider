@echo off
chcp 65001 >nul
cd /d "%~dp0"

set "PY_EXE="
for /f "delims=" %%I in ('where python 2^>nul') do if not defined PY_EXE set "PY_EXE=%%I"
if not defined PY_EXE if exist "D:\Python\python.exe" set "PY_EXE=D:\Python\python.exe"
if not defined PY_EXE (
    where py >nul 2>nul && set "PY_EXE=py -3"
)

if defined PY_EXE (
    echo 正在通知运行中的 codex-overlay-hider 优雅退出并恢复窗口...
    %PY_EXE% "%~dp0hider.py" --quit
    if not errorlevel 1 (
        timeout /t 2 >nul
        exit /b 0
    )
)

echo 未检测到可响应的守护进程，尝试兜底停止残余进程并恢复窗口...
powershell -NoProfile -Command "Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -like '*codex-overlay-hider*hider.py*' } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force; Write-Host ('已强制停止 PID=' + $_.ProcessId) }"
if defined PY_EXE (
    %PY_EXE% "%~dp0hider.py" --restore
)
timeout /t 2 >nul
