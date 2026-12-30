# Bridges a COM port to the phenix serial multicast bus, as socat does on
# Linux. PowerShell 2.0 and .NET 2.0 APIs only, so it runs on Windows 7 SP1.
param($Com, $Baud, $Addr, $Mask, $Port)

$log = "C:\phenix\serial-$Com.log"

function Log($msg) {
    Add-Content -Path $log -Value ("{0} {1}" -f (Get-Date -Format s), $msg)
}

function Has-Address($ip) {
    foreach ($nic in [Net.NetworkInformation.NetworkInterface]::GetAllNetworkInterfaces()) {
        foreach ($u in $nic.GetIPProperties().UnicastAddresses) {
            if ($u.Address.Equals($ip)) { return $true }
        }
    }
    return $false
}

$group = [Net.IPAddress]::Parse('224.1.0.1')
$local = [Net.IPAddress]::Parse($Addr)
$m     = [Net.IPAddress]::Parse($Mask).GetAddressBytes()
$l     = $local.GetAddressBytes()
$dst   = New-Object Net.IPEndPoint($group, [int]$Port)

# Drop senders outside Addr/Mask (socat range=).
function In-Subnet($ip) {
    $b = $ip.GetAddressBytes()
    for ($i = 0; $i -lt 4; $i++) {
        if (($b[$i] -band $m[$i]) -ne ($l[$i] -band $m[$i])) { return $false }
    }
    return $true
}

Log "starting: $Com at $Baud baud, $Addr/$Mask, port $Port"

# Wait for the interface address (the Linux script's ping loop).
while (-not (Has-Address $local)) { Start-Sleep -Seconds 1 }

while ($true) {
    $udp = $null
    $sp  = $null

    try {
        $udp = New-Object Net.Sockets.UdpClient
        $udp.Client.SetSocketOption('Socket', 'ReuseAddress', $true)
        $udp.Client.Bind((New-Object Net.IPEndPoint([Net.IPAddress]::Any, [int]$Port)))
        $udp.JoinMulticastGroup($group, $local)                                           # ip-add-membership
        $udp.Client.SetSocketOption('IP', 'MulticastInterface', $local.GetAddressBytes()) # replaces route add
        $udp.MulticastLoopback = $false                                                   # ip-multicast-loop=0

        $sp = New-Object IO.Ports.SerialPort($Com, [int]$Baud, [IO.Ports.Parity]::None, 8, [IO.Ports.StopBits]::One)
        $sp.Open()

        Log "bridging $Com and 224.1.0.1:$Port"

        $buf = New-Object byte[] 4096

        while ($true) {
            $busy = $false

            if ($sp.BytesToRead -gt 0) {
                $n = $sp.Read($buf, 0, $buf.Length)
                $out = New-Object byte[] $n
                [Array]::Copy($buf, $out, $n)
                [void]$udp.Send($out, $n, $dst)
                $busy = $true
            }

            if ($udp.Available -gt 0) {
                $from = New-Object Net.IPEndPoint([Net.IPAddress]::Any, 0)
                $d = $udp.Receive([ref]$from)
                if (In-Subnet $from.Address) { $sp.Write($d, 0, $d.Length) }
                $busy = $true
            }

            if (-not $busy) { Start-Sleep -Milliseconds 5 }
        }
    } catch {
        Log "error: $($_.Exception.Message); retrying in 5 seconds"
    } finally {
        if ($sp)  { $sp.Close() }
        if ($udp) { $udp.Close() }
    }

    Start-Sleep -Seconds 5
}
