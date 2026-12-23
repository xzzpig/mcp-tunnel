param([Parameter(Mandatory)][string]$Binary, [Parameter(Mandatory)][string]$Config)
$ErrorActionPreference = 'Stop'
$exe = (Resolve-Path $Binary).Path
$file = (Resolve-Path $Config).Path
$user = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
$action = New-ScheduledTaskAction -Execute $exe -Argument ('agent -config "' + $file + '"') -WorkingDirectory (Split-Path $file)
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $user
$principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName 'MCP Tunnel Agent' -Action $action -Trigger $trigger -Principal $principal -Settings $settings
