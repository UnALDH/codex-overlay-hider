@echo off
chcp 65001 >nul
cd /d "%~dp0"
echo 正在以调试日志模式启动 codex-overlay-hider...
echo 按 Ctrl+C 停止并自动恢复被隐藏的窗口。
"D:\Python\python.exe" "%~dp0hider.py"
pause
