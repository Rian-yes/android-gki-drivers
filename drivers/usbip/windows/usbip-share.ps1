<#
.SYNOPSIS
    Interactive Windows <-> Rooted Android USB/IP Share & Mount Manager.
.DESCRIPTION
    Manages usbipd-win on Windows (list, offline USB disk, bind --force, unbind, online disk)
    and the Android GKI USB/IP client over SSH (attach, detach, mount/unmount under /sdcard/USB_Drives/).
#>
#Requires -RunAsAdministrator
param(
    [string]$PhoneIP = "",
    [int]$SshPort = 0,
    [string]$WindowsIP = ""
)

$ConfigPath = Join-Path $env:USERPROFILE ".usbip-share.json"
$Saved = @{}
if (Test-Path $ConfigPath) {
    try { $Saved = Get-Content -Raw $ConfigPath | ConvertFrom-Json } catch {}
}

if (-not $PhoneIP) { $PhoneIP = if ($Saved.PhoneIP) { $Saved.PhoneIP } else { "192.168.1.5" } }
if ($SshPort -le 0) { $SshPort = if ($Saved.SshPort) { [int]$Saved.SshPort } else { 22 } }
if (-not $WindowsIP -and $Saved.WindowsIP) { $WindowsIP = $Saved.WindowsIP }

function Save-UsbIpConfig {
    @{ PhoneIP = $PhoneIP; SshPort = $SshPort; WindowsIP = $WindowsIP } |
        ConvertTo-Json | Set-Content -Path $ConfigPath -Encoding UTF8
    Write-Host "Saved settings to $ConfigPath" -ForegroundColor Green
}

$UsbipdExe = if (Get-Command usbipd -ErrorAction SilentlyContinue) {
    "usbipd"
} elseif (Test-Path "C:\Program Files\usbipd-win\usbipd.exe") {
    "C:\Program Files\usbipd-win\usbipd.exe"
} else {
    Write-Error "usbipd.exe not found. Install via: winget install usbipd"
    exit 1
}

if (-not $WindowsIP) {
    $phonePrefix = ($PhoneIP -split '\.')[0..2] -join '.'
    $candidates = Get-NetIPAddress -AddressFamily IPv4 |
        Where-Object {
            $_.IPAddress -notlike "127.*" -and
            $_.IPAddress -notlike "169.254.*" -and
            $_.PrefixOrigin -ne "WellKnown" -and
            $_.InterfaceAlias -notmatch "vEthernet|WSL|Hyper-V|Loopback|Virtual"
        }
    $WindowsIP = ($candidates | Where-Object { $_.IPAddress -like "$phonePrefix.*" } | Select-Object -First 1 -ExpandProperty IPAddress)
    if (-not $WindowsIP) {
        $WindowsIP = ($candidates | Select-Object -First 1 -ExpandProperty IPAddress)
    }
}

function Invoke-AndroidRoot {
    param([string]$Script)
    $lf = $Script -replace "`r`n", "`n"
    $lf | ssh -p $SshPort $PhoneIP "su 0 /system/bin/sh -s"
}

function Get-AndroidUsbipCmd {
    'BIN=$(command -v usbip || ls /data/adb/modules/gki_usbip_*/bin/usbip /data/vendor/fw/usbip 2>/dev/null | head -n1)'
}

function Test-IsAdmin {
    $id = [Security.Principal.WindowsIdentity]::GetCurrent()
    $p = New-Object Security.Principal.WindowsPrincipal($id)
    return $p.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}

function Show-WindowsDevices {
    Write-Host "`n=== Windows USB Devices (usbipd) ===" -ForegroundColor Cyan
    & $UsbipdExe list
    Write-Host "=== Windows USB Disks ===" -ForegroundColor Cyan
    Get-Disk | Where-Object { $_.BusType -eq 'USB' } |
        Select-Object Number, FriendlyName, OperationalStatus, IsOffline, @{N='SizeGB';E={[math]::Round($_.Size/1GB,2)}} |
        Format-Table -AutoSize
}

function Show-AndroidStatus {
    Write-Host "`n=== Android ($PhoneIP) Status ===" -ForegroundColor Cyan
    $cmd = @"
$(Get-AndroidUsbipCmd)
echo "--- Kernel Modules ---"
lsmod | grep -E "usbip_core|vhci_hcd" || echo "Not loaded"
echo "--- Attached Ports ---"
[ -n "`$BIN" ] && "`$BIN" port || echo "usbip CLI not found"
echo "--- /sdcard/USB_Drives ---"
ls -la /data/media/0/USB_Drives 2>/dev/null || echo "(empty)"
"@
    Invoke-AndroidRoot $cmd
}

function Share-And-Attach {
    if (-not (Test-IsAdmin)) {
        Write-Warning "Run PowerShell as Administrator to bind/offline Windows USB devices."
    }
    Show-WindowsDevices
    $busid = (Read-Host "Enter BUSID to share & attach (e.g. 1-14)").Trim()
    if (-not $busid) { return }
    if ($busid -notmatch '^\d+-\d+(\.\d+)*$') {
        Write-Warning "Invalid BUSID '$busid'. Use the BUSID column from usbipd (e.g. 1-4 or 1-14), not the Disk Number."
        return
    }

    $usbDisks = Get-Disk | Where-Object { $_.BusType -eq 'USB' -and -not $_.IsOffline }
    if ($usbDisks) {
        $ans = Read-Host "Set online Windows USB disk(s) offline so Windows releases locks? (Y/n)"
        if ($ans -ne 'n') {
            foreach ($d in $usbDisks) {
                Write-Host "Setting Disk $($d.Number) ($($d.FriendlyName)) offline..."
                Set-Disk -Number $d.Number -IsOffline $true
            }
        }
    }

    Write-Host "Binding $busid with usbipd (auto-restores to Windows on disconnect)..." -ForegroundColor Yellow
    & $UsbipdExe bind --busid $busid
    if ($LASTEXITCODE -ne 0) {
        $fAns = Read-Host "Normal bind failed. Retry with --force? (y/N)"
        if ($fAns -ne 'y') { return }
        & $UsbipdExe bind --force --busid $busid
        if ($LASTEXITCODE -ne 0) {
            Write-Warning "usbipd bind failed (exit $LASTEXITCODE); skipping Android attach."
            return
        }
    }

    $cmd = @"
$(Get-AndroidUsbipCmd)
"`$BIN" attach -r $WindowsIP -b $busid
sleep 3
"`$BIN" port
ls -la /dev/block/sd* 2>/dev/null | tail -n 8
"@
    Invoke-AndroidRoot $cmd

    $mntAns = Read-Host "Mount a partition to /sdcard/USB_Drives/<Label>? Enter device (e.g. /dev/block/sdg1) or leave blank to skip"
    if ($mntAns) {
        $roAns = Read-Host "Read-only (-o ro, safest over Wi-Fi)? (Y/n)"
        $roOpt = if ($roAns -eq 'n') { "" } else { "ro," }
        Mount-AndroidPartition -BlkDev $mntAns -RoPrefix $roOpt
    }
}

function Mount-AndroidPartition {
    param(
        [string]$BlkDev,
        [string]$RoPrefix = "ro,"
    )
    if (-not $BlkDev) {
        Invoke-AndroidRoot "ls -la /dev/block/sd* 2>/dev/null | tail -n 10"
        $BlkDev = Read-Host "Enter block device (e.g. /dev/block/sdg1)"
        if (-not $BlkDev) { return }
        $roAns = Read-Host "Read-only (-o ro)? (Y/n)"
        $RoPrefix = if ($roAns -eq 'n') { "" } else { "ro," }
    }
    $cmd = @"
BLK='$BlkDev'
INFO=`$(blkid "`$BLK" 2>/dev/null)
NAME=`$(printf %s "`$INFO" | sed -n 's/.*LABEL="\([^"]*\)".*/\1/p')
[ -z "`$NAME" ] && NAME=`$(printf %s "`$INFO" | sed -n 's/.*UUID="\([^"]*\)".*/\1/p')
[ -z "`$NAME" ] && NAME=`$(basename "`$BLK")
NAME=`$(printf %s "`$NAME" | tr -cd "A-Za-z0-9._ -")
[ -z "`$NAME" ] && NAME=`$(basename "`$BLK")
TGT="/data/media/0/USB_Drives/`$NAME"
mkdir -p "`$TGT" && mount -t exfat -o ${RoPrefix}uid=1023,gid=1023,fmask=0000,dmask=0000 "`$BLK" "`$TGT" &&
echo "Mounted at /sdcard/USB_Drives/`$NAME" && ls -la "/sdcard/USB_Drives/`$NAME" | head -n 10
"@
    Invoke-AndroidRoot $cmd
}

function Detach-And-Restore {
    Show-AndroidStatus
    $port = (Read-Host "Enter vhci port to detach (default 0)").Trim()
    if (-not $port) { $port = "0" }
    $busid = (Read-Host "Enter Windows BUSID to unbind (e.g. 1-14, or leave blank to unbind ALL)").Trim()

    Write-Host "Unmounting /sdcard/USB_Drives/* and detaching port $port on Android..." -ForegroundColor Yellow
    $cmd = @"
$(Get-AndroidUsbipCmd)
find /data/media/0/USB_Drives -mindepth 1 -maxdepth 1 -type d -exec nsenter --mount=/proc/1/ns/mnt -- /system/bin/sh -c 'umount "`$1" 2>/dev/null || umount -l "`$1" 2>/dev/null || true; rmdir "`$1" 2>/dev/null || true' _ {} \; 2>/dev/null || true
"`$BIN" detach -p $port 2>/dev/null || true
"`$BIN" port
"@
    Invoke-AndroidRoot $cmd

    Start-Sleep -Seconds 2
    if ($busid) {
        Write-Host "Unbinding $busid on Windows..." -ForegroundColor Yellow
        & $UsbipdExe unbind --busid $busid
    } else {
        Write-Host "Unbinding all shared devices on Windows..." -ForegroundColor Yellow
        & $UsbipdExe unbind --all
    }
    Start-Sleep -Seconds 2

    $stuck = Get-PnpDevice -FriendlyName "USBIP Shared Device" -ErrorAction SilentlyContinue
    foreach ($dev in $stuck) {
        Write-Host "Resetting stuck USBIP Shared Device ($($dev.InstanceId))..." -ForegroundColor Yellow
        pnputil /remove-device "$($dev.InstanceId)" | Out-Null
        Start-Sleep -Seconds 1
        pnputil /scan-devices | Out-Null
        Start-Sleep -Seconds 2
    }

    $offlineDisks = Get-Disk | Where-Object { $_.BusType -eq 'USB' -and $_.IsOffline }
    foreach ($d in $offlineDisks) {
        Write-Host "Bringing Disk $($d.Number) ($($d.FriendlyName)) back online..." -ForegroundColor Green
        Set-Disk -Number $d.Number -IsOffline $false
    }
    Show-WindowsDevices
}

while ($true) {
    Write-Host "`n==========================================" -ForegroundColor DarkCyan
    Write-Host " GKI USB/IP Manager (PC: $WindowsIP -> Phone: ${PhoneIP}:$SshPort)" -ForegroundColor Cyan
    Write-Host "==========================================" -ForegroundColor DarkCyan
    Write-Host "1) List Windows USB devices & disks"
    Write-Host "2) Check Android USB/IP & mount status"
    Write-Host "3) Share & Attach USB device to Android"
    Write-Host "4) Mount Android block device to /sdcard/USB_Drives/<Label>"
    Write-Host "5) Unmount, Detach & Restore device to Windows"
    Write-Host "6) Change Phone IP / Windows IP"
    Write-Host "0) Exit"
    $choice = Read-Host "Select"

    switch ($choice) {
        "1" { Show-WindowsDevices }
        "2" { Show-AndroidStatus }
        "3" { Share-And-Attach }
        "4" { Mount-AndroidPartition }
        "5" { Detach-And-Restore }
        "6" {
            $p = Read-Host "Phone IP [$PhoneIP]"; if ($p) { $PhoneIP = $p }
            $sp = Read-Host "SSH Port [$SshPort]"; if ($sp) { $SshPort = [int]$sp }
            $w = Read-Host "Windows IP [$WindowsIP]"; if ($w) { $WindowsIP = $w }
            Save-UsbIpConfig
        }
        "0" { break }
        default { Write-Host "Invalid option." }
    }
    if ($choice -eq "0") { break }
}
