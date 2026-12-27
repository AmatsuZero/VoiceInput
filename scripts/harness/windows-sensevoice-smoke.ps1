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

    Get-VerifiedFile "$modelUrl/test_wavs/zh.wav" (Join-Path $root "zh.wav") "b77f1794fe374a0ba1ee1dc458bfaf9349496cbbfc32780c50ba3c5a7ad8e373"
    Get-VerifiedFile "$modelUrl/test_wavs/en.wav" (Join-Path $root "en.wav") "eb1eb008904465b74c304aad8342e8c7d3c6e61ffe9f66adcaca9cf0f76a93f4"

    $env:VOICEINPUT_ASR_TEST_ROOT = $root
    cargo test --locked --release -p voiceinput-onnx --test sensevoice_wav -- --ignored
    if ($LASTEXITCODE -ne 0) {
        throw "VoiceInput Windows WAV transcription smoke test failed"
    }
} finally {
    Remove-Item Env:VOICEINPUT_ASR_TEST_ROOT -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $root -Force -Recurse
}
