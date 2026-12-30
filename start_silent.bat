@echo off
chcp 65001 >nul
cd /d "%~dp0"
start "" "D:\Python\pythonw.exe" "%~dp0hider.py" --quiet
echo 已在后台启动 codex-overlay-hider（无黑框）。
echo 如需停止，请运行 stop.bat。
timeout /t 2 >nul
