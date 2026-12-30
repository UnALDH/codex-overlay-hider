@echo off
chcp 65001 >nul
cd /d "%~dp0"

set "PY_EXE="
for /f "delims=" %%I in ('where python 2^>nul') do if not defined PY_EXE set "PY_EXE=%%I"
if not defined PY_EXE if exist "D:\Python\python.exe" set "PY_EXE=D:\Python\python.exe"
if not defined PY_EXE (
    where py >nul 2>nul && set "PY_EXE=py -3"
)
if not defined PY_EXE (
    echo 未找到 Python 解释器，请将 python.exe 加入系统 PATH。
    pause
    exit /b 1
)

echo 正在以调试日志模式启动 codex-overlay-hider（含托盘开关）...
echo 按 Ctrl+C 或通过托盘菜单停止并自动恢复被隐藏的窗口。
%PY_EXE% "%~dp0hider.py"
pause
