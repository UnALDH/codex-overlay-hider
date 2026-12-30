@echo off
cd /d "%~dp0"

set "PY_EXE="
for /f "delims=" %%I in ('where python 2^>nul') do if not defined PY_EXE set "PY_EXE=%%I"
if not defined PY_EXE if exist "D:\Python\python.exe" set "PY_EXE=D:\Python\python.exe"

if defined PY_EXE (
    echo Requesting running codex-overlay-hider to quit and restore windows...
    "%PY_EXE%" "%~dp0hider.py" --quit
    if not errorlevel 1 (
        timeout /t 2 >nul
        exit /b 0
    )
) else (
    where py >nul 2>nul
    if not errorlevel 1 (
        echo Requesting running codex-overlay-hider to quit and restore windows...
        py -3 "%~dp0hider.py" --quit
        if not errorlevel 1 (
            timeout /t 2 >nul
            exit /b 0
        )
    )
)

echo No responsive daemon found. Trying fallback stop and restore...
powershell -NoProfile -Command "Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -like '*codex-overlay-hider*hider.py*' } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force; Write-Host ('Force stopped PID=' + $_.ProcessId) }"
if defined PY_EXE (
    "%PY_EXE%" "%~dp0hider.py" --restore
) else (
    where py >nul 2>nul && py -3 "%~dp0hider.py" --restore
)
timeout /t 2 >nul
