@echo off
cd /d "%~dp0"

set "PYW_EXE="
for /f "delims=" %%I in ('where pythonw 2^>nul') do if not defined PYW_EXE set "PYW_EXE=%%I"
if not defined PYW_EXE if exist "D:\Python\pythonw.exe" set "PYW_EXE=D:\Python\pythonw.exe"

if defined PYW_EXE (
    start "" "%PYW_EXE%" "%~dp0hider.py" --quiet
    goto :started
)

where pyw >nul 2>nul
if not errorlevel 1 (
    start "" pyw -3 "%~dp0hider.py" --quiet
    goto :started
)

echo pythonw.exe not found. Please add Python to PATH or use start_debug.bat.
pause
exit /b 1

:started
echo codex-overlay-hider started in background (no console, tray enabled).
echo Use the system tray icon to toggle, or run stop.bat to exit gracefully.
timeout /t 2 >nul
