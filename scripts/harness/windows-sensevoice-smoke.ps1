# Run only against the public, pinned SenseVoice fixtures.
param(
    [Parameter(Mandatory)]
    [string] $AppExe
)

$ErrorActionPreference = "Stop"
$PSNativeCommandUseErrorActionPreference = $false
$utf8 = [System.Text.UTF8Encoding]::new($false)

function Get-VerifiedFile($Url, $Path, $ExpectedHash) {
    Invoke-WebRequest -Uri $Url -OutFile $Path -MaximumRetryCount 3 -RetryIntervalSec 2
    if ((Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash -ine $ExpectedHash) {
        throw "SHA-256 mismatch for $(Split-Path -Leaf $Path)"
    }
}

function Invoke-McpRequest($Reader, $Writer, $Id, $Method, $Params) {
    $request = @{ jsonrpc = "2.0"; id = $Id; method = $Method; params = $Params }
    try {
        $Writer.WriteLine(($request | ConvertTo-Json -Depth 6 -Compress))
        $Writer.Flush()
        $line = $Reader.ReadLineAsync().WaitAsync([TimeSpan]::FromSeconds(60)).GetAwaiter().GetResult()
        if ([string]::IsNullOrEmpty($line)) {
            throw "Empty response"
        }
        $response = ConvertFrom-Json -InputObject $line -AsHashtable
    } catch {
        throw "VoiceInput MCP request $Id ($Method) did not return valid JSON within 60 seconds"
    }
    if ($response.id -ne $Id -or $response.jsonrpc -ne "2.0" -or $null -eq $response.result) {
        throw "Unexpected VoiceInput MCP response for request $Id ($Method)"
    }
    return $response.result
}

function Invoke-FileTranscription($Reader, $Writer, $Id, $Wav) {
    Invoke-McpRequest $Reader $Writer $Id "tools/call" @{
        name = "transcribe_audio_file"
        arguments = @{ file_path = $Wav; polish_mode = "raw" }
    }
}

$root = Join-Path ([System.IO.Path]::GetTempPath()) ("voiceinput-sensevoice-" + [guid]::NewGuid())
$previousTestRoot = $env:VOICEINPUT_ASR_TEST_ROOT
New-Item -ItemType Directory -Path $root | Out-Null
try {
    $archive = Join-Path $root "onnxruntime-win-x64-1.20.1.zip"
    Get-VerifiedFile "https://github.com/microsoft/onnxruntime/releases/download/v1.20.1/onnxruntime-win-x64-1.20.1.zip" $archive "78d447051e48bd2e1e778bba378bec4ece11191c9e538cf7b2c4a4565e8f5581"
    $runtimeDir = Join-Path $root "Runtime"
    New-Item -ItemType Directory -Path $runtimeDir | Out-Null
    Expand-Archive -LiteralPath $archive -DestinationPath $root
    Copy-Item -LiteralPath (Join-Path $root "onnxruntime-win-x64-1.20.1/lib/onnxruntime.dll") -Destination $runtimeDir

    $revision = "2365baeacb507f821a0c8120fcee3d484dba7a07"
    $modelUrl = "https://huggingface.co/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-2024-07-17/resolve/$revision"
    $modelDir = Join-Path $root "Models/onnx-sensevoice-small-int8"
    New-Item -ItemType Directory -Path $modelDir | Out-Null
    $model = Join-Path $modelDir "model.int8.onnx"
    $tokens = Join-Path $modelDir "tokens.txt"
    Get-VerifiedFile "$modelUrl/model.int8.onnx" $model "c71f0ce00bec95b07744e116345e33d8cbbe08cef896382cf907bf4b51a2cd51"
    Get-VerifiedFile "$modelUrl/tokens.txt" $tokens "f449eb28dc567533d7fa59be34e2abca8784f771850c78a47fb731a31429a1dc"

    $fixtures = @(
        @{
            Name = "zh.wav"
            WavHash = "b77f1794fe374a0ba1ee1dc458bfaf9349496cbbfc32780c50ba3c5a7ad8e373"
            ResultHash = "b24d17ea592c7155b1192985145f764d86693784f3b20983a2d3eb271a2e8e3f"
        }
        @{
            Name = "en.wav"
            WavHash = "eb1eb008904465b74c304aad8342e8c7d3c6e61ffe9f66adcaca9cf0f76a93f4"
            ResultHash = "c54bb5348f3f36afd84475955f195ef31754eec713a196181a945ee710abd038"
        }
    )
    foreach ($fixture in $fixtures) {
        Get-VerifiedFile "$modelUrl/test_wavs/$($fixture.Name)" (Join-Path $root $fixture.Name) $fixture.WavHash
    }

    $env:VOICEINPUT_ASR_TEST_ROOT = $root
    cargo test --locked --release -p voiceinput-onnx --test sensevoice_wav -- --ignored
    if ($LASTEXITCODE -ne 0) {
        throw "VoiceInput native WAV transcription smoke test failed"
    }

    $appData = Join-Path $root "VoiceInput"
    New-Item -ItemType Directory -Path $appData | Out-Null
    Set-Content -LiteralPath (Join-Path $appData "config.json") -Value '{"localMcpEnabled":true}' -Encoding utf8
    $stdout = Join-Path $root "app.stdout"
    $stderr = Join-Path $root "app.stderr"
    $spokenResults = [System.Collections.Generic.List[string]]::new()
    $appLaunch = @{
        FilePath = (Resolve-Path -LiteralPath $AppExe).Path
        Environment = @{ LOCALAPPDATA = $root }
        RedirectStandardOutput = $stdout
        RedirectStandardError = $stderr
        PassThru = $true
        NoNewWindow = $true
    }
    $app = Start-Process @appLaunch
    try {
        $pipe = [System.IO.Pipes.NamedPipeClientStream]::new(
            ".", "voiceinput-mcp", [System.IO.Pipes.PipeDirection]::InOut, [System.IO.Pipes.PipeOptions]::Asynchronous
        )
        try {
            $pipe.Connect(15000)
            $reader = [System.IO.StreamReader]::new($pipe, $utf8, $false, 1024, $true)
            $writer = [System.IO.StreamWriter]::new($pipe, $utf8, 1024, $true)
            $hello = Invoke-McpRequest $reader $writer 1 "initialize" @{}
            if ($hello.serverInfo.name -ne "voiceinput-local-mcp" -or $app.HasExited) {
                throw "VoiceInput release app did not start the expected MCP server"
            }
            $missing = Invoke-FileTranscription $reader $writer 2 (Join-Path $root "zh.wav")
            if ($missing.isError -ne $true -or $missing.content[0].text -notlike "*Unable to read the local SenseVoice model*") {
                throw "Release app did not return the expected missing-model error"
            }
            Write-Host "Release app MCP rejected the missing model"

            Move-Item -LiteralPath (Join-Path $root "Models") -Destination $appData
            Move-Item -LiteralPath $runtimeDir -Destination $appData
            $id = 3
            foreach ($fixture in $fixtures) {
                $reply = Invoke-FileTranscription $reader $writer $id (Join-Path $root $fixture.Name)
                if ($reply.isError -ne $false -or $reply.content[0].type -ne "text") {
                    throw "Release app MCP transcription failed for $($fixture.Name)"
                }
                try {
                    $result = ConvertFrom-Json -InputObject $reply.content[0].text -AsHashtable
                } catch {
                    throw "Release app returned an invalid transcription result for $($fixture.Name)"
                }
                if ($result.engineId -ne "onnx-sensevoice-small-int8" -or [string]::IsNullOrWhiteSpace($result.rawText)) {
                    throw "Release app returned an unexpected engine or empty result for $($fixture.Name)"
                }
                $actual = [Convert]::ToHexString([System.Security.Cryptography.SHA256]::HashData($utf8.GetBytes($result.rawText)))
                if ($actual -ine $fixture.ResultHash) {
                    throw "Release app MCP result hash mismatch for $($fixture.Name)"
                }
                $spokenResults.Add($result.rawText)
                if ($result.finalText -and $result.finalText -cne $result.rawText) {
                    $spokenResults.Add($result.finalText)
                }
                Write-Host "Release app MCP verified $($fixture.Name) result hash"
                $id++
            }
            if ($app.HasExited) {
                throw "VoiceInput release app exited during the MCP smoke test"
            }
        } finally {
            $pipe.Dispose()
        }
    } finally {
        if (-not $app.HasExited) {
            $app.Kill()
        }
        $app.WaitForExit()
        $app.Dispose()
    }

    $logs = @($stdout, $stderr)
    $logDir = Join-Path $appData "Logs"
    if (Test-Path -LiteralPath $logDir) {
        $logs += @(Get-ChildItem -LiteralPath $logDir -File -Filter "*.jsonl" | ForEach-Object FullName)
    }
    foreach ($log in $logs) {
        $contents = [System.IO.File]::ReadAllText($log, $utf8)
        foreach ($spoken in $spokenResults) {
            $jsonText = ConvertTo-Json -InputObject $spoken -Compress
            $jsonText = $jsonText.Substring(1, $jsonText.Length - 2)
            if ($contents.Contains($spoken) -or $contents.Contains($jsonText)) {
                throw "A fixture transcription appeared in VoiceInput logs"
            }
        }
    }
    Write-Host "Release app output and diagnostic logs contained no fixture transcription"
} finally {
    $env:VOICEINPUT_ASR_TEST_ROOT = $previousTestRoot
    Remove-Item -LiteralPath $root -Force -Recurse
}
