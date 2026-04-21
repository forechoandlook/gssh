var path = require('path');
var child_process = require('child_process');

function resolvePlatformPkg() {
  var p = process.platform; // 'darwin', 'linux', 'win32'
  var a = process.arch;     // 'x64', 'arm64'
  var name = '@zzzwy/gssh-' + p + '-' + a;
  var npmPrefix = child_process.execSync('npm config get prefix', { encoding: 'utf8' }).trim();
  var pkgDir = path.join(npmPrefix, 'lib', 'node_modules', name);
  var ext = p === 'win32' ? '.exe' : '';
  return {
    name: name,
    pkgDir: pkgDir,
    bin: path.join(pkgDir, 'gssh' + ext),
    daemonBin: path.join(pkgDir, 'gssh-daemon' + ext),
    npmPrefix: npmPrefix,
    ext: ext,
  };
}

module.exports = resolvePlatformPkg;
