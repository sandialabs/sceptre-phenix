# Installs the phenix-tunneler build for this Windows computer from the latest
# phenix release on GitHub, and adds it to the PATH of the user.
# install-tunneler.sh does the same on Linux and macOS: keep the options of the two scripts alike.
#
#   -Url URL      Download from the phenix server at URL, not from GitHub
#   -Release TAG  Download the GitHub release TAG, not the latest one
#   -Dir DIR      Install in DIR, and do not change the PATH
#                 (default: %LOCALAPPDATA%\Programs\phenix-tunneler)

# A function that throws: Invoke-Expression runs this file in the user's own
# session, where exit closes the window and a variable that is set here stays.
function Install-PhenixTunneler {
    [CmdletBinding()] # refuses an unknown option
    param(
        [ValidateNotNullOrEmpty()][string]$Url,
        [ValidateNotNullOrEmpty()][string]$Release,
        [ValidateNotNullOrEmpty()][string]$Dir
    )

    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # the progress bar makes downloads slow in PowerShell 5.1

    # Only a 32-bit process has PROCESSOR_ARCHITEW6432, which is the architecture of Windows.
    $cpu = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    $arch = switch ($cpu) {
        'AMD64' { 'amd64' }
        'ARM64' { 'arm64' }
        default { throw "No phenix-tunneler build for Windows on '$cpu'. On Linux and macOS, use install-tunneler.sh." }
    }

    $releases = 'https://github.com/sandialabs/sceptre-phenix/releases'
    if ($Url -and $Release) {
        throw 'Use -Url or -Release, not both.'
    } elseif ($Url) {
        $base = $Url.TrimEnd('/') + '/downloads/tunneler'
    } elseif ($Release) {
        $base = "$releases/download/$Release"
    } else {
        $base = "$releases/latest/download"
    }

    $addPath = -not $Dir
    if ($addPath) { $Dir = Join-Path $env:LOCALAPPDATA 'Programs\phenix-tunneler' }
    $Dir = (New-Item -ItemType Directory -Force -Path $Dir).FullName

    $build = "phenix-tunneler-windows-$arch.exe"
    $new = Join-Path $Dir 'phenix-tunneler.new.exe'
    try {
        Write-Host "Downloading $base/$build"
        try {
            Invoke-WebRequest -UseBasicParsing -Uri "$base/$build" -OutFile $new
        } catch {
            throw "Could not download ${build}: $($_.Exception.Message)"
        }

        # A phenix server with no tunneler builds sends its web page, which does not start.
        try { $version = & $new --version } catch { $version = '' }
        if ("$version" -notlike 'phenix-tunneler version *') { throw "$base has no $build that runs on this computer." }

        Move-Item -Force -LiteralPath $new -Destination (Join-Path $Dir 'phenix-tunneler.exe')
    } finally {
        Remove-Item -Force -LiteralPath $new -ErrorAction SilentlyContinue
    }
    Write-Host "Installed $version in $Dir"

    if ($addPath) {
        # The stored value: [Environment] gives it with its %VARIABLES% replaced, and a write would lose them.
        $key = 'registry::HKEY_CURRENT_USER\Environment'
        $path = (Get-Item -LiteralPath $key).GetValue('Path', '', 'DoNotExpandEnvironmentNames')
        $entries = @($path -split ';' | Where-Object { $_ })
        if ($entries -notcontains $Dir) {
            Set-ItemProperty -LiteralPath $key -Name Path -Type ExpandString -Value (($entries + $Dir) -join ';')
            # Removes a variable that does not exist, which makes Windows announce the changed environment.
            [Environment]::SetEnvironmentVariable('PHENIX_TUNNELER_INSTALL', [NullString]::Value, 'User')
            Write-Host "Added $Dir to your PATH. Open a new terminal to use phenix-tunneler in it."
        }
        if (($env:Path -split ';') -notcontains $Dir) { $env:Path += ";$Dir" }
    }
}

# throw, because an unknown option alone does not stop a script or set its exit code
try { Install-PhenixTunneler @args } catch { throw }
