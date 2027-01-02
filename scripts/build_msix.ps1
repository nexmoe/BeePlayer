# Package BeePlayer for Microsoft Store as an unsigned MSIX (Microsoft Store signs during certification).
param(
    [Parameter(Mandatory = $true)]
    [string]$Version,

    [Parameter(Mandatory = $true)]
    [string]$DistDir,

    [Parameter(Mandatory = $true)]
    [string]$OutputPath,

    [string]$IdentityName = "Nexmoe.BeePlayer",
    [string]$Publisher = "CN=D23BB833-5C9D-4C6D-80C1-B479A01E5645",
    [string]$PublisherDisplayName = "Nexmoe",
    [string]$DisplayName = "BeePlayer",
    [string]$Architecture = "x64",
    [string]$MediaDir = "",
    [string]$CliExe = "",
    [string]$PluginExe = ""
)

$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

function Resolve-MsixVersion {
    param([string]$RawVersion)
    $clean = ($RawVersion.Trim() -replace "^v", "")
    if ($clean -notmatch "^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$") {
        throw "Microsoft Store MSIX requires stable MAJOR.MINOR.PATCH version, got '$RawVersion'"
    }
    return "$clean.0"
}

function Find-MakeAppx {
    $preferredArchs = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { @("arm64", "x64") } else { @("x64", "arm64") }
    foreach ($hostArch in $preferredArchs) {
        $candidates = @()
        foreach ($root in @("${env:ProgramFiles(x86)}\Windows Kits\10\bin", "${env:ProgramFiles}\Windows Kits\10\bin")) {
            if (Test-Path $root) {
                $candidates += Get-ChildItem -Path $root -Filter "makeappx.exe" -Recurse -ErrorAction SilentlyContinue |
                    Where-Object { $_.FullName -match "\\$hostArch\\makeappx\.exe$" }
            }
        }
        $selected = $candidates | Sort-Object FullName -Descending | Select-Object -First 1
        if ($selected) {
            return $selected.FullName
        }
    }
    throw "makeappx.exe not found in Windows Kits 10"
}

function New-ResizedIcon {
    param(
        [string]$SourcePath,
        [string]$DestPath,
        [int]$Width,
        [int]$Height,
        [bool]$FillDarkBackground = $false
    )
    Add-Type -AssemblyName System.Drawing
    $src = [System.Drawing.Image]::FromFile((Resolve-Path $SourcePath).Path)
    try {
        $bmp = New-Object System.Drawing.Bitmap($Width, $Height, [System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
        try {
            $g = [System.Drawing.Graphics]::FromImage($bmp)
            try {
                $g.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
                $g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::HighQuality
                $g.PixelOffsetMode = [System.Drawing.Drawing2D.PixelOffsetMode]::HighQuality
                $g.CompositingQuality = [System.Drawing.Drawing2D.CompositingQuality]::HighQuality
                if ($FillDarkBackground) {
                    $g.Clear([System.Drawing.Color]::FromArgb(255, 11, 12, 16))
                    $iconSide = [int][Math]::Floor([Math]::Min($Width, $Height) * 0.62)
                    $x = [int][Math]::Floor(($Width - $iconSide) / 2)
                    $y = [int][Math]::Floor(($Height - $iconSide) / 2)
                    $g.DrawImage($src, $x, $y, $iconSide, $iconSide)
                } else {
                    $g.Clear([System.Drawing.Color]::Transparent)
                    $g.DrawImage($src, 0, 0, $Width, $Height)
                }
            } finally {
                $g.Dispose()
            }
            $bmp.Save($DestPath, [System.Drawing.Imaging.ImageFormat]::Png)
        } finally {
            $bmp.Dispose()
        }
    } finally {
        $src.Dispose()
    }
}

$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$msixVersion = Resolve-MsixVersion -RawVersion $Version
$makeAppx = Find-MakeAppx
$distAbs = (Resolve-Path $DistDir).Path

if (-not (Test-Path (Join-Path $distAbs "BeePlayer.exe"))) {
    throw "Missing BeePlayer.exe in $distAbs"
}

$stageDir = Join-Path ([System.IO.Path]::GetTempPath()) ("beeplayer-msix-stage-" + [System.Guid]::NewGuid().ToString("N"))
$assetsDir = Join-Path $stageDir "Assets"
New-Item -ItemType Directory -Path $assetsDir -Force | Out-Null

try {
    Copy-Item (Join-Path $distAbs "BeePlayer.exe") (Join-Path $stageDir "BeePlayer.exe") -Force
    foreach ($dll in (Get-ChildItem -Path $distAbs -Filter "*.dll" -File)) {
        Copy-Item $dll.FullName (Join-Path $stageDir $dll.Name) -Force
    }
    if ($MediaDir -and (Test-Path $MediaDir)) {
        foreach ($dll in (Get-ChildItem -Path $MediaDir -Filter "*.dll" -File)) {
            Copy-Item $dll.FullName (Join-Path $stageDir $dll.Name) -Force
        }
        $mediaNotices = Join-Path $MediaDir "MediaNotices"
        if (Test-Path $mediaNotices) {
            Copy-Item $mediaNotices (Join-Path $stageDir "MediaNotices") -Recurse -Force
        }
    } elseif (Test-Path (Join-Path $distAbs "MediaNotices")) {
        Copy-Item (Join-Path $distAbs "MediaNotices") (Join-Path $stageDir "MediaNotices") -Recurse -Force
    }

    if (-not (Test-Path (Join-Path $stageDir "libmpv-2.dll"))) {
        throw "Refusing to build Microsoft Store MSIX without bundled libmpv-2.dll"
    }
    if (-not (Test-Path (Join-Path $stageDir "MediaNotices\SOURCES.tsv"))) {
        throw "Refusing to build Microsoft Store MSIX without MediaNotices\SOURCES.tsv"
    }

    foreach ($doc in @("LICENSE", "THIRD_PARTY_LICENSES.md", "PRIVACY.md")) {
        $srcDoc = Join-Path $repoRoot $doc
        if (Test-Path $srcDoc) {
            Copy-Item $srcDoc (Join-Path $stageDir $doc) -Force
        }
    }
    if ($CliExe -and (Test-Path $CliExe)) {
        Copy-Item $CliExe (Join-Path $stageDir "beeplayer-cli.exe") -Force
    }
    if ($PluginExe -and (Test-Path $PluginExe)) {
        Copy-Item $PluginExe (Join-Path $stageDir "beeplayer-plugin.exe") -Force
    }

    $iconSource = Join-Path $repoRoot "assets\brand\app-icon.png"
    if (-not (Test-Path $iconSource)) {
        $iconSource = Join-Path $repoRoot "internal\app\assets\beeplayer.png"
    }
    New-ResizedIcon -SourcePath $iconSource -DestPath (Join-Path $assetsDir "StoreLogo.png") -Width 50 -Height 50
    New-ResizedIcon -SourcePath $iconSource -DestPath (Join-Path $assetsDir "Square44x44Logo.png") -Width 44 -Height 44
    New-ResizedIcon -SourcePath $iconSource -DestPath (Join-Path $assetsDir "Square150x150Logo.png") -Width 150 -Height 150
    New-ResizedIcon -SourcePath $iconSource -DestPath (Join-Path $assetsDir "Wide310x150Logo.png") -Width 310 -Height 150 -FillDarkBackground $true
    New-ResizedIcon -SourcePath $iconSource -DestPath (Join-Path $assetsDir "SplashScreen.png") -Width 620 -Height 300 -FillDarkBackground $true

    $fileTypes = @(
        ".mp4", ".m4v", ".mkv", ".mov", ".avi", ".webm", ".ts", ".mts", ".m2ts",
        ".flv", ".wmv", ".mpg", ".mpeg", ".3gp", ".ogv", ".vob",
        ".mp3", ".flac", ".aac", ".m4a", ".ogg", ".opus", ".wav", ".wma", ".aiff", ".alac", ".mka",
        ".m3u", ".m3u8", ".pls", ".beeplugin"
    )
    $fileTypeXml = ($fileTypes | ForEach-Object { "              <uap:FileType>$_</uap:FileType>" }) -join "`n"

    $escapedIdentity = [System.Security.SecurityElement]::Escape($IdentityName)
    $escapedPublisher = [System.Security.SecurityElement]::Escape($Publisher)
    $escapedPublisherDisplay = [System.Security.SecurityElement]::Escape($PublisherDisplayName)
    $escapedDisplay = [System.Security.SecurityElement]::Escape($DisplayName)

    $manifest = @"
<?xml version="1.0" encoding="utf-8"?>
<Package
  xmlns="http://schemas.microsoft.com/appx/manifest/foundation/windows10"
  xmlns:uap="http://schemas.microsoft.com/appx/manifest/uap/windows10"
  xmlns:rescap="http://schemas.microsoft.com/appx/manifest/foundation/windows10/restrictedcapabilities"
  IgnorableNamespaces="uap rescap">
  <Identity
    Name="$escapedIdentity"
    Publisher="$escapedPublisher"
    Version="$msixVersion"
    ProcessorArchitecture="$Architecture" />
  <Properties>
    <DisplayName>$escapedDisplay</DisplayName>
    <PublisherDisplayName>$escapedPublisherDisplay</PublisherDisplayName>
    <Logo>Assets\StoreLogo.png</Logo>
  </Properties>
  <Dependencies>
    <TargetDeviceFamily Name="Windows.Desktop" MinVersion="10.0.19041.0" MaxVersionTested="10.0.26100.0" />
  </Dependencies>
  <Resources>
    <Resource Language="en-US" />
  </Resources>
  <Applications>
    <Application
      Id="BeePlayer"
      Executable="BeePlayer.exe"
      EntryPoint="Windows.FullTrustApplication">
      <uap:VisualElements
        DisplayName="$escapedDisplay"
        Description="Native GPU-accelerated cross-platform cinema media player with HDR, NAS/cloud library, and AI assistant."
        BackgroundColor="transparent"
        Square150x150Logo="Assets\Square150x150Logo.png"
        Square44x44Logo="Assets\Square44x44Logo.png">
        <uap:DefaultTile Wide310x150Logo="Assets\Wide310x150Logo.png" />
        <uap:SplashScreen Image="Assets\SplashScreen.png" BackgroundColor="#0B0C10" />
      </uap:VisualElements>
      <Extensions>
        <uap:Extension Category="windows.protocol">
          <uap:Protocol Name="beeplayer">
            <uap:DisplayName>BeePlayer</uap:DisplayName>
          </uap:Protocol>
        </uap:Extension>
        <uap:Extension Category="windows.fileTypeAssociation">
          <uap:FileTypeAssociation Name="beeplayer-media">
            <uap:DisplayName>BeePlayer Media</uap:DisplayName>
            <uap:SupportedFileTypes>
$fileTypeXml
            </uap:SupportedFileTypes>
          </uap:FileTypeAssociation>
        </uap:Extension>
      </Extensions>
    </Application>
  </Applications>
  <Capabilities>
    <Capability Name="internetClient" />
    <Capability Name="privateNetworkClientServer" />
    <rescap:Capability Name="runFullTrust" />
  </Capabilities>
</Package>
"@

    $manifestPath = Join-Path $stageDir "AppxManifest.xml"
    [System.IO.File]::WriteAllText($manifestPath, $manifest, (New-Object System.Text.UTF8Encoding($false)))

    $outDir = Split-Path -Parent $OutputPath
    if ($outDir) {
        New-Item -ItemType Directory -Path $outDir -Force | Out-Null
    }
    Write-Host "Packing MSIX with $makeAppx -> $OutputPath"
    & $makeAppx pack /v /o /d $stageDir /p $OutputPath
    if ($LASTEXITCODE -ne 0) {
        throw "makeappx.exe exited with code $LASTEXITCODE"
    }

    # Verify essential entries inside the MSIX archive.
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $zip = [System.IO.Compression.ZipFile]::OpenRead((Resolve-Path $OutputPath).Path)
    try {
        $names = $zip.Entries | ForEach-Object { $_.FullName }
        foreach ($required in @(
            "AppxManifest.xml",
            "BeePlayer.exe",
            "Sqlitecore.dll",
            "libmpv-2.dll",
            "MediaNotices/SOURCES.tsv",
            "Assets/StoreLogo.png",
            "Assets/Square44x44Logo.png",
            "Assets/Square150x150Logo.png",
            "Assets/Wide310x150Logo.png",
            "Assets/SplashScreen.png"
        )) {
            if ($names -notcontains $required) {
                throw "MSIX archive is missing required entry: $required"
            }
        }
        Write-Host "Verified MSIX package ($($zip.Entries.Count) entries): $OutputPath"
    } finally {
        $zip.Dispose()
    }
} finally {
    if (Test-Path $stageDir) {
        Remove-Item $stageDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}
