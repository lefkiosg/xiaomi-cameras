# Lets cameras on the local network answer this app. Run as administrator.
#   firewall.ps1            add the rule
#   firewall.ps1 -Remove    remove it
# It looks for the programs beside this script, then in the dist folder.
param([switch]$Remove)
$ErrorActionPreference = 'Stop'
$name = 'Xiaomi Cameras'
$programs = foreach ($folder in $PSScriptRoot, "$PSScriptRoot\..\dist") {
    foreach ($file in 'xiaomi-cameras.exe', 'xiaomi-cameras-light.exe') {
        $path = [IO.Path]::GetFullPath("$folder\$file")
        if (Test-Path -LiteralPath $path) { $path }
    }
}
if (-not $Remove -and -not $programs) { throw 'Put this script in the same folder as xiaomi-cameras.exe.' }
Get-NetFirewallRule -DisplayName $name -ErrorAction SilentlyContinue | Remove-NetFirewallRule
if (-not $Remove) {
    foreach ($exe in $programs) {
        New-NetFirewallRule -DisplayName $name -Direction Inbound -Action Allow -Protocol UDP `
            -Program $exe -RemoteAddress LocalSubnet -Profile Any `
            -Description 'Replies from Xiaomi cameras on the local network' | Out-Null
    }
}
