# Installs or updates tack on Windows: https://github.com/gettack/tack
#
#   irm https://tack.naosis.me/install.ps1 | iex
#   & ([scriptblock]::Create((irm https://tack.naosis.me/install.ps1))) -Version 0.5.0
#
# This script:
#   - downloads the release archive from GitHub Releases, with SHA256SUMS and
#     its minisign signature, into a temporary directory;
#   - checks the SHA-256 sum, and the signature if minisign is installed;
#   - installs %LOCALAPPDATA%\Programs\tack\tack.exe and adds that directory to
#     the PATH of your account.
# It needs no administrator rights, never installs Docker, never touches the
# firewall or services, and writes nowhere else.
#
# Run the script again to update tack.
param([string]$Version = '')

function Install-Tack([string]$Version) {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $releases = 'https://github.com/gettack/tack/releases'
    # minisign public key of the releases (see RELEASING.md).
    $publicKey = 'RWQ2x6DLm0vW6V/SOdFXOrSk+cgV5ZWn29xQtwWEjRyLfxybgveMHU1U'

    $Version = $Version -replace '^v', ''
    if ($Version -and $Version -notmatch '^\d+\.\d+\.\d+$') { throw "invalid version: $Version (expected X.Y.Z)" }

    # A 32-bit PowerShell gives the architecture of Windows in the first one.
    $machine = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    $arch = switch ($machine) {
        'AMD64' { 'amd64' }
        'ARM64' { 'arm64' }
        default { throw "unsupported architecture $machine (amd64 or arm64 required)" }
    }
    $tar = Join-Path $env:SystemRoot 'System32\tar.exe'
    if (-not (Test-Path $tar)) { throw 'tar.exe not found: Windows 10 version 1803 or later is required' }
    if (-not (Get-Command git -ErrorAction SilentlyContinue)) { throw 'git not found: install Git for Windows first (https://git-scm.com)' }
    if (-not (Get-Command docker -ErrorAction SilentlyContinue)) {
        Write-Warning 'docker is missing: the compose/* shortcuts will not work. tack does not install it.'
    }

    $archive = "tack_windows_$arch.tar.gz"
    $base = if ($Version) { "$releases/download/v$Version" } else { "$releases/latest/download" }
    $temp = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid().ToString())
    New-Item -ItemType Directory $temp | Out-Null
    try {
        Write-Host "Downloading $archive $(if ($Version) { "($Version)" } else { '(latest version)' })"
        foreach ($file in $archive, 'SHA256SUMS', 'SHA256SUMS.minisig') {
            Invoke-WebRequest -UseBasicParsing "$base/$file" -OutFile (Join-Path $temp $file)
        }

        $sums = Join-Path $temp 'SHA256SUMS'
        $expected = foreach ($line in Get-Content $sums) {
            $sum, $name = $line -split '  ', 2
            if ($name -eq $archive) { $sum }
        }
        if (-not $expected) { throw "$archive is not in SHA256SUMS" }
        $actual = (Get-FileHash -Algorithm SHA256 (Join-Path $temp $archive)).Hash
        if ($actual -ne $expected) { throw "wrong SHA-256 checksum for ${archive}: installation cancelled" }
        Write-Host 'SHA-256 checksum verified'
        if (Get-Command minisign -ErrorAction SilentlyContinue) {
            minisign -Vq -P $publicKey -m $sums -x "$sums.minisig"
            if ($LASTEXITCODE -ne 0) { throw 'invalid signature for SHA256SUMS: installation cancelled' }
            Write-Host 'minisign signature verified'
        }
        else {
            Write-Warning 'minisign is missing: the signature of SHA256SUMS is not checked'
        }

        & $tar -xzf (Join-Path $temp $archive) -C $temp tack.exe
        if ($LASTEXITCODE -ne 0) { throw "cannot extract $archive" }
        $directory = Join-Path $env:LOCALAPPDATA 'Programs\tack'
        $binary = Join-Path $directory 'tack.exe'
        New-Item -ItemType Directory -Force $directory | Out-Null
        if (Test-Path $binary) {
            # Windows can rename a running program, not replace it.
            if (Test-Path "$binary.old") { Remove-Item -Force "$binary.old" }
            Move-Item $binary "$binary.old"
        }
        Move-Item (Join-Path $temp 'tack.exe') $binary
        $installed = & $binary version
        if ($LASTEXITCODE -ne 0) { throw "$binary does not start" }
        Write-Host "$installed installed in $binary"
        Add-ToUserPath $directory
    }
    finally {
        Remove-Item -Recurse -Force $temp
    }

    Write-Host ''
    Write-Host 'Next steps:'
    Write-Host "  1. project secrets: $env:LOCALAPPDATA\tack\<project>.env"
    Write-Host '  2. in the project repository: tack init, then tack validate and tack plan'
    Write-Host '  3. deploy: tack deploy'
    Write-Host 'Uninstall: tack uninstall (--purge also deletes secrets, history and logs)'
}

function Add-ToUserPath([string]$Directory) {
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
    try {
        # Read without expanding, so that entries such as %USERPROFILE% stay as they are.
        $path = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        if (($path -split ';') -contains $Directory) { return }
        $entries = @($path -split ';' | Where-Object { $_ }) + $Directory
        $key.SetValue('Path', ($entries -join ';'), [Microsoft.Win32.RegistryValueKind]::ExpandString)
    }
    finally {
        $key.Close()
    }
    # Any change made this way tells open programs to read the variables again.
    [Environment]::SetEnvironmentVariable('TACK_INSTALL', $null, 'User')
    $env:Path = "$env:Path;$Directory"
    Write-Host "$Directory added to your PATH"
}

# Everything is in functions, called on the last line: a truncated download
# runs nothing.
Install-Tack $Version
