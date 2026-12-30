@echo off
cd /d "%~dp0"

set "PY_EXE="
for /f "delims=" %%I in ('where python 2^>nul') do if not defined PY_EXE set "PY_EXE=%%I"
if not defined PY_EXE if exist "D:\Python\python.exe" set "PY_EXE=D:\Python\python.exe"

if defined PY_EXE (
    echo Starting codex-overlay-hider in debug mode with tray icon...
    echo Press Ctrl+C or use the tray menu to stop and restore windows.
    "%PY_EXE%" "%~dp0hider.py"
    pause
    exit /b %ERRORLEVEL%
)

where py >nul 2>nul
if not errorlevel 1 (
    echo Starting codex-overlay-hider in debug mode with tray icon...
    echo Press Ctrl+C or use the tray menu to stop and restore windows.
    py -3 "%~dp0hider.py"
    pause
    exit /b %ERRORLEVEL%
)

echo Python interpreter not found. Please add python.exe to PATH.
pause
exit /b 1
