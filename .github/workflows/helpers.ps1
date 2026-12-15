# Shared by the installer tests in build.yml.

$InstallDir = "$env:LOCALAPPDATA\Programs\ComputerCleaner"
$StartMenuLink = "$env:APPDATA\Microsoft\Windows\Start Menu\Programs\ComputerCleaner.lnk"
$DesktopLink = Join-Path ([Environment]::GetFolderPath('Desktop')) 'ComputerCleaner.lnk'
$UninstallKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\ComputerCleaner'

function Save-Screenshot([string]$Path) {
  Add-Type -AssemblyName System.Windows.Forms, System.Drawing
  $screen = [System.Windows.Forms.SystemInformation]::VirtualScreen
  $bmp = New-Object System.Drawing.Bitmap $screen.Width, $screen.Height
  [System.Drawing.Graphics]::FromImage($bmp).CopyFromScreen($screen.Left, $screen.Top, 0, 0, $bmp.Size)
  $bmp.Save((Join-Path $PWD $Path))
}
