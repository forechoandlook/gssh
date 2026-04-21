#!/usr/bin/env node
var child_process = require('child_process');
var resolvePlatformPkg = require('./resolve-platform-pkg.js');
var pkg = resolvePlatformPkg();
var c = child_process.spawn(pkg.daemonBin, process.argv.slice(2), { stdio: 'inherit' });
c.on('exit', function (code) { process.exit(code || 0); });
