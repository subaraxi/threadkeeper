# Install or update Threadkeep on Windows with one command, in PowerShell:
#
#   irm https://raw.githubusercontent.com/subaraxi/threadkeeper/main/scripts/install.ps1 | iex
#
# What it does:
#
#   1. Downloads the newest Windows release from GitHub, with the release's
#      SHA256SUMS.txt, and checks the download against it.
#   2. Puts the program in %LOCALAPPDATA%\Programs\Threadkeep and adds
#      Threadkeep to your Start menu.
#   3. Starts Threadkeep, which opens it in your browser.
#
# It needs no administrator rights and changes nothing outside your own user
# folder. Running it again updates Threadkeep to the newest version. Your
# settings and saved threads are never touched.

& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'  # much faster downloads in Windows PowerShell 5
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $repo = 'subaraxi/threadkeeper'
    $archive = 'threadkeep-windows-amd64.zip'
    $base = "https://github.com/$repo/releases/latest/download"
    # For the release workflow, which tests this script before the files are published.
    if ($env:THREADKEEP_RELEASE_URL) { $base = $env:THREADKEEP_RELEASE_URL }
    $dest = Join-Path $env:LOCALAPPDATA 'Programs\Threadkeep'
    $exe = Join-Path $dest 'threadkeep.exe'

    $work = Join-Path ([IO.Path]::GetTempPath()) ('threadkeep-install-' + [guid]::NewGuid())
    New-Item -ItemType Directory -Path $work | Out-Null
    try {
        Write-Host 'Downloading Threadkeep...'
        Invoke-WebRequest -UseBasicParsing -Uri "$base/$archive" -OutFile (Join-Path $work $archive)
        Invoke-WebRequest -UseBasicParsing -Uri "$base/SHA256SUMS.txt" -OutFile (Join-Path $work 'SHA256SUMS.txt')

        Write-Host 'Checking the download...'
        $want = $null
        foreach ($line in Get-Content (Join-Path $work 'SHA256SUMS.txt')) {
            $parts = $line -split '\s+'
            if ($parts.Count -ge 2 -and $parts[1] -eq $archive) { $want = $parts[0] }
        }
        if (-not $want) { throw "$archive is not listed in SHA256SUMS.txt" }
        $got = (Get-FileHash -Algorithm SHA256 (Join-Path $work $archive)).Hash
        if ($got -ne $want) { throw 'The download does not match SHA256SUMS.txt (damaged or altered). Nothing was installed.' }

        Expand-Archive -Path (Join-Path $work $archive) -DestinationPath (Join-Path $work 'x')
        $src = Join-Path $work 'x\threadkeep-windows\threadkeep.exe'
        if (-not (Test-Path $src)) { throw 'Unexpected archive layout. Nothing was installed.' }

        # Windows cannot replace a program while it runs.
        $running = Get-Process -Name threadkeep -ErrorAction SilentlyContinue |
            Where-Object { $_.Path -eq $exe }
        if ($running) {
            throw 'Threadkeep is running. Click "Stop threadkeep" on its Settings page, then run this command again.'
        }

        Write-Host 'Installing...'
        New-Item -ItemType Directory -Force -Path $dest | Out-Null
        Copy-Item -Force $src $exe
        $readme = Join-Path $work 'x\threadkeep-windows\README-Windows.txt'
        if (Test-Path $readme) { Copy-Item -Force $readme $dest }

        $lnk = Join-Path ([Environment]::GetFolderPath('Programs')) 'Threadkeep.lnk'
        $shell = New-Object -ComObject WScript.Shell
        $shortcut = $shell.CreateShortcut($lnk)
        $shortcut.TargetPath = $exe
        $shortcut.WorkingDirectory = $dest
        $shortcut.Description = 'Threadkeep'
        $shortcut.Save()

        $ver = (& $exe version) -join ''
        Write-Host ''
        Write-Host "Installed $ver in $dest"
        Write-Host 'Open it any time from the Start menu (search for "Threadkeep").'
        Write-Host ''
        Write-Host 'Starting Threadkeep. It opens in your browser at http://127.0.0.1:8787/home'
        Start-Process -FilePath $exe -WorkingDirectory $dest
    }
    catch {
        Write-Host ''
        Write-Host "Threadkeep install: $($_.Exception.Message)" -ForegroundColor Red
    }
    finally {
        Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
    }
}
