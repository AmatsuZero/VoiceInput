# Run only against the public, pinned SenseVoice fixtures.
$ErrorActionPreference = "Stop"
$PSNativeCommandUseErrorActionPreference = $false

function Get-VerifiedFile($Url, $Path, $ExpectedHash) {
    Invoke-WebRequest -Uri $Url -OutFile $Path -MaximumRetryCount 3 -RetryIntervalSec 2
    if ((Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash -ine $ExpectedHash) {
        throw "SHA-256 mismatch for $(Split-Path -Leaf $Path)"
    }
}

$root = Join-Path ([System.IO.Path]::GetTempPath()) ("voiceinput-sensevoice-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $root | Out-Null
try {
    $release = "v1.12.23"
    $package = "sherpa-onnx-$release-win-x64-shared-MD-Release-no-tts"
    $archive = Join-Path $root "$package.tar.bz2"
    Get-VerifiedFile "https://github.com/k2-fsa/sherpa-onnx/releases/download/$release/$package.tar.bz2" $archive "40615495e92b06ce0ff65edcf87c925147db2a2855568b76f85282e84a6a32e1"
    tar -xf $archive -C $root
    if ($LASTEXITCODE -ne 0) {
        throw "Unable to extract the verified reference executable"
    }
    $executable = Join-Path $root "$package/bin/sherpa-onnx-offline.exe"

    $revision = "2365baeacb507f821a0c8120fcee3d484dba7a07"
    $modelUrl = "https://huggingface.co/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-2024-07-17/resolve/$revision"
    $model = Join-Path $root "model.int8.onnx"
    $tokens = Join-Path $root "tokens.txt"
    Get-VerifiedFile "$modelUrl/model.int8.onnx" $model "c71f0ce00bec95b07744e116345e33d8cbbe08cef896382cf907bf4b51a2cd51"
    Get-VerifiedFile "$modelUrl/tokens.txt" $tokens "f449eb28dc567533d7fa59be34e2abca8784f771850c78a47fb731a31429a1dc"

    $fixtures = @(
        @{ Id = "zh"; Wav = "b77f1794fe374a0ba1ee1dc458bfaf9349496cbbfc32780c50ba3c5a7ad8e373"; Result = "b24d17ea592c7155b1192985145f764d86693784f3b20983a2d3eb271a2e8e3f" },
        @{ Id = "en"; Wav = "eb1eb008904465b74c304aad8342e8c7d3c6e61ffe9f66adcaca9cf0f76a93f4"; Result = "c54bb5348f3f36afd84475955f195ef31754eec713a196181a945ee710abd038" }
    )
    [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
    foreach ($fixture in $fixtures) {
        $wav = Join-Path $root "$($fixture.Id).wav"
        Get-VerifiedFile "$modelUrl/test_wavs/$($fixture.Id).wav" $wav $fixture.Wav
        $referenceOutput = & $executable "--sense-voice-model=$model" "--tokens=$tokens" "--provider=cpu" "--num-threads=2" "--sense-voice-language=auto" $wav 2>&1
        if ($LASTEXITCODE -ne 0) {
            throw "CPU inference failed for fixture $($fixture.Id) with exit code $LASTEXITCODE"
        }
        $results = [regex]::Matches(($referenceOutput -join "`n"), '"text"\s*:\s*("(?:\\.|[^"\\])*")')
        if ($results.Count -ne 1) {
            throw "Expected one recognition result for fixture $($fixture.Id)"
        }
        $result = $results[0].Groups[1].Value | ConvertFrom-Json -ErrorAction SilentlyContinue
        if ([string]::IsNullOrWhiteSpace($result)) {
            throw "Empty recognition result for fixture $($fixture.Id)"
        }
        $digest = [Convert]::ToHexString([System.Security.Cryptography.SHA256]::HashData([Text.Encoding]::UTF8.GetBytes($result)))
        if ($digest -ine $fixture.Result) {
            throw "Recognition result mismatch for fixture $($fixture.Id)"
        }
        Write-Host "SenseVoice CPU reference passed for fixture $($fixture.Id)"
    }
} finally {
    Remove-Item -LiteralPath $root -Force -Recurse
}
