package main

// Scripts de l'application de test, pour PowerShell.
const (
	startScript = `$server = Start-Process $env:TACK_TEST_SERVER -ArgumentList $TACK_PORT, (Get-Content version) -WindowStyle Hidden -PassThru
Set-Content "$TACK_SLOT.pid" $server.Id`
	stopScript = `if (Test-Path "$TACK_SLOT.pid") {
  Stop-Process -Id (Get-Content "$TACK_SLOT.pid") -Force -ErrorAction SilentlyContinue
  Remove-Item "$TACK_SLOT.pid"
}`
	failScript = "cmd /c 'exit 7'\nWrite-Output never"
	slowScript = "Start-Sleep 60"
)
