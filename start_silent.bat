@echo off
chcp 65001 >nul
cd /d "%~dp0"

set "PYW_EXE="
for /f "delims=" %%I in ('where pythonw 2^>nul') do if not defined PYW_EXE set "PYW_EXE=%%I"
if not defined PYW_EXE if exist "D:\Python\pythonw.exe" set "PYW_EXE=D:\Python\pythonw.exe"
if not defined PYW_EXE (
    where pyw >nul 2>nul && set "PYW_EXE=pyw -3"
)
if not defined PYW_EXE (
    echo 未找到 pythonw.exe，请将 Python 加入系统 PATH 或使用 start_debug.bat。
    pause
    exit /b 1
)

start "" %PYW_EXE% "%~dp0hider.py" --quiet
echo 已在后台启动 codex-overlay-hider（无黑框，已启用托盘开关）。
echo 可通过系统托盘图标切换开关，或运行 stop.bat 优雅停止。
timeout /t 2 >nul
