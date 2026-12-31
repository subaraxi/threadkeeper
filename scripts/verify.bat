@echo off
rem Rebuild a Threadkeep release from its public source code and check that
rem the result is byte-for-byte identical to the program in the release.
rem
rem   verify.bat               latest release, Windows program
rem   verify.bat v1.1.3        a specific release
rem   verify.bat v1.1.3 linux-amd64
rem                            another platform's program
rem                            (windows-amd64, linux-amd64,
rem                             macos-arm64, macos-amd64)
rem
rem What it does, all inside one temporary folder that is deleted at the end
rem (nothing is installed, nothing outside that folder is changed):
rem
rem   1. Downloads the release archive and its SHA256SUMS.txt from GitHub and
rem      checks the archive against it.
rem   2. Downloads Go 1.27.4 from proxy.golang.org (Google's official Go
rem      download server) and checks it against the SHA-256 written below.
rem   3. Reads which Go version built the release, and lets Go fetch exactly
rem      that version (Go checks it against its public checksum database).
rem   4. Downloads the release's source code and builds it with the same
rem      settings as the release workflow (.github/workflows/release.yml).
rem   5. Compares the two programs and prints MATCH or DIFFERENT.
rem
rem Uses only tools built into Windows 10 and 11: curl, tar and certutil.
rem Releases built before v1.1.3 also need git (their programs embed the git
rem commit they were built from, which can only be reproduced from a git
rem checkout). Downloads about 200 MB and takes a few minutes.

setlocal EnableExtensions
set "REPO=subaraxi/threadkeeper"
set "BOOT=go1.27.4"

where curl >nul 2>&1 || (echo verify: needs curl, included in Windows 10 and later & exit /b 2)
where tar >nul 2>&1 || (echo verify: needs tar, included in Windows 10 and later & exit /b 2)
where certutil >nul 2>&1 || (echo verify: needs certutil & exit /b 2)

rem --- this computer ------------------------------------------------------------
set "PLAT="
if /i "%PROCESSOR_ARCHITECTURE%"=="AMD64" set "PLAT=windows-amd64"
if /i "%PROCESSOR_ARCHITEW6432%"=="AMD64" set "PLAT=windows-amd64"
if /i "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "PLAT=windows-arm64"
if not defined PLAT (echo verify: unsupported processor %PROCESSOR_ARCHITECTURE% & exit /b 2)
if "%PLAT%"=="windows-amd64" set "BOOTSHA=f9a896604cbef34e9d4340233922fc4f849d6804f29e9b01b9257439ff569d38"
if "%PLAT%"=="windows-arm64" set "BOOTSHA=6500e5273bc700dda9ff815a9d612286cb223dabd2b460d7c43dc3020976c42a"

rem --- what to check --------------------------------------------------------------
set "VERSION=%~1"
set "TARGET=%~2"
if not defined VERSION set "VERSION=latest"
if not defined TARGET set "TARGET=windows-amd64"

if /i "%TARGET%"=="windows-amd64" (set "TGOOS=windows" & set "TGOARCH=amd64" & set "ARCHIVE=threadkeep-windows-amd64.zip" & set "PROG=threadkeep-windows\threadkeep.exe")
if /i "%TARGET%"=="linux-amd64" (set "TGOOS=linux" & set "TGOARCH=amd64" & set "ARCHIVE=threadkeep-linux-amd64.tar.gz" & set "PROG=threadkeep-linux\threadkeep")
if /i "%TARGET%"=="macos-arm64" (set "TGOOS=darwin" & set "TGOARCH=arm64" & set "ARCHIVE=threadkeep-macos-arm64.tar.gz" & set "PROG=threadkeep-macos-arm64\threadkeep")
if /i "%TARGET%"=="macos-amd64" (set "TGOOS=darwin" & set "TGOARCH=amd64" & set "ARCHIVE=threadkeep-macos-amd64.tar.gz" & set "PROG=threadkeep-macos-amd64\threadkeep")
if not defined ARCHIVE (echo verify: unknown platform "%TARGET%" - use windows-amd64, linux-amd64, macos-arm64 or macos-amd64 & exit /b 2)

if /i not "%VERSION%"=="latest" goto :haveversion
set "URL="
for /f "delims=" %%u in ('curl -sSfLI -o NUL -w "%%{url_effective}" "https://github.com/%REPO%/releases/latest"') do set "URL=%%u"
if not defined URL (echo verify: could not reach GitHub & exit /b 2)
for %%a in ("%URL:/=" "%") do set "VERSION=%%~a"
:haveversion
if /i not "%VERSION:~0,1%"=="v" set "VERSION=v%VERSION%"

set "WORK=%TEMP%\threadkeep-verify-%RANDOM%%RANDOM%"
mkdir "%WORK%" || (echo verify: could not create a temporary folder & exit /b 2)
pushd "%WORK%"

echo Checking Threadkeep %VERSION% (%TARGET%)

rem --- 1. the release --------------------------------------------------------------
echo 1/5 Downloading the release and its checksums
set "REL=https://github.com/%REPO%/releases/download/%VERSION%"
rem THREADKEEP_RELEASE_URL is for the release workflow, which checks the files on
rem its own machine before they are published.
if defined THREADKEEP_RELEASE_URL set "REL=%THREADKEEP_RELEASE_URL%"
curl -sSfLo SHA256SUMS.txt "%REL%/SHA256SUMS.txt" || (set "ERR=release %VERSION% not found" & goto :fail)
curl -sSfLo "%ARCHIVE%" "%REL%/%ARCHIVE%" || (set "ERR=%ARCHIVE% not found in release %VERSION%" & goto :fail)
call :sha256 "%ARCHIVE%" GOT
findstr /i /b /c:"%GOT%  %ARCHIVE%" SHA256SUMS.txt >nul || (set "ERR=%ARCHIVE% does not match SHA256SUMS.txt (download damaged or altered)" & goto :fail)
mkdir released
tar -xf "%ARCHIVE%" -C released || (set "ERR=could not extract %ARCHIVE%" & goto :fail)
if not exist "released\%PROG%" (set "ERR=unexpected archive layout: released\%PROG% not found" & goto :fail)
call :sha256 "released\%PROG%" RELEASED

rem --- 2. Go itself ----------------------------------------------------------------
echo 2/5 Downloading Go %BOOT% from proxy.golang.org
curl -sSfLo go.zip "https://proxy.golang.org/golang.org/toolchain/@v/v0.0.1-%BOOT%.%PLAT%.zip" || (set "ERR=could not download Go" & goto :fail)
call :sha256 go.zip GOSHA
if /i not "%GOSHA%"=="%BOOTSHA%" (set "ERR=the Go download does not match its expected checksum" & goto :fail)
mkdir goboot
tar -xf go.zip -C goboot || (set "ERR=could not extract Go" & goto :fail)
set "GOBIN=%WORK%\goboot\golang.org\toolchain@v0.0.1-%BOOT%.%PLAT%\bin\go.exe"
if not exist "%GOBIN%" (set "ERR=unexpected Go download layout" & goto :fail)

rem A clean environment: only what this build needs, so settings on this
rem computer cannot change the result.
for %%v in (GOROOT GOFLAGS GOAMD64 GOARM64 GOARM GO386 GOEXPERIMENT GODEBUG CC CXX CGO_CFLAGS CGO_LDFLAGS) do set "%%v="
set "GOENV=off"
set "GOPATH=%WORK%\gopath"
set "GOCACHE=%WORK%\cache"
set "GOFLAGS=-modcacherw"
set "GOPROXY=https://proxy.golang.org"
set "GOSUMDB=sum.golang.org"
set "GOWORK=off"
set "GOTOOLCHAIN=local"

rem --- 3. which Go built the release ----------------------------------------------
echo 3/5 Reading which Go version built the release
set "TOOLCHAIN="
for /f "tokens=*" %%l in ('""%GOBIN%" version "released\%PROG%""') do set "VLINE=%%l"
for %%w in (%VLINE%) do set "TOOLCHAIN=%%w"
if not "%TOOLCHAIN:~0,4%"=="go1." (set "ERR=could not read the Go version from the released program" & goto :fail)
set "STAMPED=no"
"%GOBIN%" version -m "released\%PROG%" | findstr /c:"vcs.revision" >nul && set "STAMPED=yes"
echo     built with %TOOLCHAIN%

rem --- 4. the source, built the same way -----------------------------------------
echo 4/5 Downloading the source code of %VERSION% and building it
if "%STAMPED%"=="no" goto :archive
where git >nul 2>&1 || (set "ERR=releases before v1.1.3 need git to verify; install git or check v1.1.3 or later" & goto :fail)
git -c advice.detachedHead=false clone -q --depth 1 --branch "%VERSION%" "https://github.com/%REPO%.git" src || (set "ERR=could not download the source code" & goto :fail)
set "BUILDVCS=auto"
goto :build
:archive
curl -sSfLo src.tar.gz "https://github.com/%REPO%/archive/refs/tags/%VERSION%.tar.gz" || (set "ERR=could not download the source code" & goto :fail)
mkdir src
tar -xzf src.tar.gz -C src --strip-components=1 || (set "ERR=could not extract the source code" & goto :fail)
set "BUILDVCS=false"
:build
set "GOTOOLCHAIN=%TOOLCHAIN%"
set "CGO_ENABLED=0"
set "GOOS=%TGOOS%"
set "GOARCH=%TGOARCH%"
rem Releases from v1.1.4 carry their version number (-X main.version=...);
rem earlier ones were built without it, so try that too if the first differs.
pushd src
"%GOBIN%" build -trimpath -buildvcs=%BUILDVCS% -ldflags="-s -w -X main.version=%VERSION%" -o "%WORK%\rebuilt" ./cmd/threadkeep
set "BUILDERR=%ERRORLEVEL%"
popd
if not "%BUILDERR%"=="0" (set "ERR=the build failed" & goto :fail)
call :sha256 rebuilt REBUILT
if /i "%RELEASED%"=="%REBUILT%" goto :compare
pushd src
"%GOBIN%" build -trimpath -buildvcs=%BUILDVCS% -ldflags="-s -w" -o "%WORK%\rebuilt" ./cmd/threadkeep
set "BUILDERR=%ERRORLEVEL%"
popd
if not "%BUILDERR%"=="0" (set "ERR=the build failed" & goto :fail)
call :sha256 rebuilt REBUILT
:compare

rem --- 5. compare -------------------------------------------------------------------
echo 5/5 Comparing
echo     released program: %RELEASED%
echo     rebuilt program:  %REBUILT%
if /i "%RELEASED%"=="%REBUILT%" goto :match
echo.
echo DIFFERENT: the released program does not match a rebuild from source.
echo Please report it as described in https://github.com/%REPO%/blob/main/SECURITY.md
set "RESULT=1"
goto :cleanup
:match
echo.
echo MATCH: the program in Threadkeep %VERSION% (%TARGET%) is exactly what its
echo public source code builds to. Nothing was added or changed.
set "RESULT=0"
goto :cleanup

:fail
echo verify: %ERR%
set "RESULT=2"

:cleanup
popd
attrib -r "%WORK%\*" /s /d >nul 2>&1
rd /s /q "%WORK%" 2>nul
endlocal & exit /b %RESULT%

rem --- helpers -----------------------------------------------------------------------
rem :sha256 <file> <variable>  sets <variable> to the file's SHA-256, lowercase hex.
:sha256
set "%~2="
for /f "skip=1 delims=" %%h in ('certutil -hashfile "%~1" SHA256') do if not defined %~2 set "%~2=%%h"
call set "%~2=%%%~2: =%%"
exit /b 0
