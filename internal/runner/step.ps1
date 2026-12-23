# Runs a tack step and stops at its first failure, like "set -e" in sh.
# Windows PowerShell 5.1 only stops on its own errors, not when a program
# returns a non-zero code: a check is added after each statement that runs one.
# A condition such as "if (program)" and a "try { program } catch { }" can
# still tolerate a failure.
param([string]$TackScript)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$OutputEncoding = New-Object System.Text.UTF8Encoding($false)
try { [Console]::OutputEncoding = $OutputEncoding } catch { }

# ${TACK_TAG} works as in sh, in addition to $env:TACK_TAG.
foreach ($entry in Get-ChildItem Env:TACK_*) { Set-Variable -Name $entry.Name -Value $entry.Value }

function Assert-TackExitCode {
    if ($global:LASTEXITCODE) {
        $failure = New-Object System.Exception("exit code $global:LASTEXITCODE")
        $failure.Data['TackExitCode'] = $global:LASTEXITCODE
        $global:LASTEXITCODE = 0
        throw $failure
    }
}

$text = [IO.File]::ReadAllText($TackScript)
$tokens = $null
$errors = $null
$ast = [System.Management.Automation.Language.Parser]::ParseInput($text, [ref]$tokens, [ref]$errors)
if ($errors) {
    foreach ($problem in $errors) {
        [Console]::Error.WriteLine("line $($problem.Extent.StartLineNumber): $($problem.Message)")
    }
    exit 1
}

$statements = $ast.FindAll({
        param($node)
        ($node -is [System.Management.Automation.Language.PipelineAst] -or
        $node -is [System.Management.Automation.Language.AssignmentStatementAst]) -and
        ($node.Parent -is [System.Management.Automation.Language.NamedBlockAst] -or
        $node.Parent -is [System.Management.Automation.Language.StatementBlockAst]) -and
        $node.Find({ param($child) $child -is [System.Management.Automation.Language.CommandAst] }, $false)
    }, $true)
# From the end, so that each insertion leaves the earlier positions valid.
foreach ($statement in ($statements | Sort-Object { $_.Extent.EndOffset } -Descending)) {
    $text = $text.Insert($statement.Extent.EndOffset, '; Assert-TackExitCode')
}

try {
    . ([scriptblock]::Create($text))
}
catch {
    $code = $_.Exception.Data['TackExitCode']
    if ($code) { exit $code }
    [Console]::Error.WriteLine($_.Exception.Message)
    exit 1
}
exit 0
