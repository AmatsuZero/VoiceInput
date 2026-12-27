import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const extRoot = path.resolve(__dirname, '..');
const repoRoot = path.resolve(extRoot, '..');

const EXPECTED_HOST_NAME = 'com.voiceinput.browser_bridge';

function readJson(filePath) {
  if (!fs.existsSync(filePath)) {
    throw new Error(`Missing required JSON file: ${filePath}`);
  }
  return JSON.parse(fs.readFileSync(filePath, 'utf8'));
}

function verifyBuiltExtensions() {
  const bundles = [
    {
      target: 'chrome',
      dir: path.join(extRoot, 'dist', 'chrome-mv3'),
      files: ['manifest.json', 'background.js', 'content.js', 'sidepanel.html'],
      requiredPermissions: ['sidePanel', 'tabs', 'scripting', 'storage', 'nativeMessaging'],
    },
    {
      target: 'safari',
      dir: path.join(extRoot, 'dist', 'safari-mv3'),
      files: ['manifest.json', 'background.js', 'content.js', 'popup.html'],
      requiredPermissions: ['tabs', 'scripting', 'storage', 'nativeMessaging'],
    },
    {
      target: 'firefox',
      dir: path.join(extRoot, 'dist', 'firefox-mv3'),
      files: ['manifest.json', 'background.js', 'content.js', 'sidebar.html'],
      requiredPermissions: ['tabs', 'scripting', 'storage', 'nativeMessaging'],
    },
  ];

  let firefoxGeckoId = '';

  for (const bundle of bundles) {
    for (const relFile of bundle.files) {
      const fullPath = path.join(bundle.dir, relFile);
      if (!fs.existsSync(fullPath)) {
        throw new Error(`Missing built artifact for ${bundle.target}: ${fullPath}`);
      }
    }

    const manifest = readJson(path.join(bundle.dir, 'manifest.json'));
    if (manifest.manifest_version !== 3) {
      throw new Error(`Expected manifest_version 3 in ${bundle.dir}/manifest.json`);
    }

    const perms = Array.isArray(manifest.permissions) ? manifest.permissions : [];
    for (const perm of bundle.requiredPermissions) {
      if (!perms.includes(perm)) {
        throw new Error(`Missing required permission "${perm}" in ${bundle.target} manifest.json`);
      }
    }

    if (bundle.target === 'firefox') {
      const gecko = manifest.browser_specific_settings?.gecko;
      if (!gecko?.id || typeof gecko.id !== 'string') {
        throw new Error('Firefox manifest.json missing browser_specific_settings.gecko.id');
      }
      if (!Array.isArray(gecko.data_collection_permissions?.required)) {
        throw new Error(
          'Firefox manifest.json missing browser_specific_settings.gecko.data_collection_permissions.required',
        );
      }
      if (!Array.isArray(manifest.background?.scripts) || manifest.background?.service_worker) {
        throw new Error('Firefox MV3 manifest must use background.scripts (not service_worker)');
      }
      if (perms.includes('sidePanel')) {
        throw new Error('Firefox MV3 manifest must not declare Chrome-only sidePanel permission');
      }
      firefoxGeckoId = gecko.id;
    }
  }

  return { firefoxGeckoId };
}

function verifyNativeMessagingHosts(firefoxGeckoId) {
  const hostManifests = [
    {
      platform: 'macos',
      browser: 'chrome',
      path: path.join(
        repoRoot,
        'BrowserBridge',
        'platform',
        'macos',
        'com.daubert.voiceinput.bridge.chrome.json',
      ),
    },
    {
      platform: 'macos',
      browser: 'firefox',
      path: path.join(
        repoRoot,
        'BrowserBridge',
        'platform',
        'macos',
        'com.voiceinput.browser_bridge.firefox.json',
      ),
    },
    {
      platform: 'windows',
      browser: 'chrome',
      path: path.join(
        repoRoot,
        'BrowserBridge',
        'platform',
        'windows',
        'com.daubert.voiceinput.bridge.chrome.json',
      ),
    },
    {
      platform: 'windows',
      browser: 'firefox',
      path: path.join(
        repoRoot,
        'BrowserBridge',
        'platform',
        'windows',
        'com.voiceinput.browser_bridge.firefox.json',
      ),
    },
  ];

  for (const item of hostManifests) {
    const manifest = readJson(item.path);
    if (manifest.name !== EXPECTED_HOST_NAME) {
      throw new Error(
        `Native Messaging host name mismatch in ${item.path}: expected "${EXPECTED_HOST_NAME}", got "${manifest.name}"`,
      );
    }
    if (manifest.type !== 'stdio') {
      throw new Error(
        `Native Messaging host type mismatch in ${item.path}: expected "stdio", got "${manifest.type}"`,
      );
    }
    if (typeof manifest.path !== 'string' || !manifest.path.trim()) {
      throw new Error(`Native Messaging host missing executable path in ${item.path}`);
    }

    if (item.browser === 'chrome') {
      if (!Array.isArray(manifest.allowed_origins) || manifest.allowed_origins.length === 0) {
        throw new Error(`Chrome Native Messaging host missing allowed_origins in ${item.path}`);
      }
    } else if (item.browser === 'firefox') {
      const allowed = Array.isArray(manifest.allowed_extensions) ? manifest.allowed_extensions : [];
      if (!allowed.includes(firefoxGeckoId)) {
        throw new Error(
          `Firefox Native Messaging host ${item.path} allowed_extensions (${JSON.stringify(allowed)}) does not include Firefox manifest gecko.id "${firefoxGeckoId}"`,
        );
      }
    }
  }

  return hostManifests.length;
}

function main() {
  const { firefoxGeckoId } = verifyBuiltExtensions();
  const checkedHosts = verifyNativeMessagingHosts(firefoxGeckoId);
  console.log(
    JSON.stringify(
      {
        ok: true,
        verifiedExtensions: ['chrome-mv3', 'safari-mv3', 'firefox-mv3'],
        verifiedNativeHostManifests: checkedHosts,
        expectedHostName: EXPECTED_HOST_NAME,
        firefoxGeckoId,
      },
      null,
      2,
    ),
  );
}

try {
  main();
} catch (err) {
  console.error('[verify-contracts] Failed:', err instanceof Error ? err.message : String(err));
  process.exit(1);
}
