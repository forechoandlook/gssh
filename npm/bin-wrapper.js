#!/usr/bin/env node
var net = require('net');
var path = require('path');
var fs = require('fs');
var child_process = require('child_process');
var os = require('os');
var resolvePlatformPkg = require('./resolve-platform-pkg.js');

var DAEMON_HOST = '127.0.0.1';
var DAEMON_PORT = 7272;
var DAEMON_ADDR = DAEMON_HOST + ':' + DAEMON_PORT;

var pkg = resolvePlatformPkg();
var expectedVersion = require('./package.json').version;

function needsInstall() {
  if (!fs.existsSync(pkg.bin)) return true;
  try {
    var pkgJson = JSON.parse(fs.readFileSync(path.join(pkg.pkgDir, 'package.json'), 'utf8'));
    return pkgJson.version !== expectedVersion;
  } catch (e) { return true; }
}

if (needsInstall()) {
  console.error('gssh: installing platform binary ' + pkg.name + '@' + expectedVersion + '...');
  var daemonSymlink = path.join(pkg.npmPrefix, 'bin', 'gssh-daemon' + pkg.ext);
  var tmpDir = path.join(os.tmpdir(), 'gssh-install-' + Date.now());
  child_process.execSync(
    'mkdir -p ' + tmpDir + ' && cd ' + tmpDir +
    ' && npm pack ' + pkg.name + '@' + expectedVersion + ' && tar -xzf *.tgz && rm *.tgz',
    { stdio: 'inherit' }
  );
  var extracted = path.join(tmpDir, 'package');
  try { fs.rmSync(pkg.pkgDir, { recursive: true }); } catch (_) {}
  fs.mkdirSync(path.dirname(pkg.pkgDir), { recursive: true });
  fs.renameSync(extracted, pkg.pkgDir);
  try { fs.unlinkSync(daemonSymlink); } catch (_) {}
  fs.copyFileSync(pkg.daemonBin, daemonSymlink);
  fs.chmodSync(daemonSymlink, 0o755);
  fs.rmSync(tmpDir, { recursive: true, force: true });
  console.log('gssh ' + expectedVersion + ' installed');
}

var client = net.createConnection({ host: DAEMON_HOST, port: DAEMON_PORT });
client.setTimeout(500);
var daemonRunning = false;
client.on('connect', function () { daemonRunning = true; client.destroy(); });
client.on('error', function () {});
client.on('timeout', function () { client.destroy(); });
client.on('close', function () {
  if (!daemonRunning) {
    console.error('gssh: starting daemon on ' + DAEMON_ADDR + '...');
    child_process.spawn(pkg.daemonBin, ['-addr', DAEMON_ADDR], {
      stdio: 'ignore', detached: true, shell: false
    }).unref();
    setTimeout(runGssh, 800);
  } else {
    runGssh();
  }
});

function runGssh() {
  var c = child_process.spawn(pkg.bin, ['-addr', DAEMON_ADDR].concat(process.argv.slice(2)), { stdio: 'inherit' });
  c.on('exit', function (code) { process.exit(code || 0); });
}
