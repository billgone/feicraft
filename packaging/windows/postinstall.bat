@echo off
setlocal
set "BASE=%LOCALAPPDATA%"
if not defined BASE set "BASE=%USERPROFILE%\AppData\Local"
set "LOG=%BASE%\FeiCraft\postinstall.log"
if not exist "%BASE%\FeiCraft" mkdir "%BASE%\FeiCraft"
echo postinstall start > "%LOG%"
powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "%BASE%\Programs\FeiCraft\SetShortcutAumid.ps1" >> "%LOG%" 2>&1
set "RC=%ERRORLEVEL%"
echo postinstall exit=%RC% >> "%LOG%"
exit /b %RC%
