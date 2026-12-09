if (!process.stdin.isTTY) throw new Error('Viewer fixture requires a PTY');
process.stdin.setRawMode(true);
process.stdin.resume();
process.stdin.on('data', () => process.stdout.write(`VIEWER_PID=${process.pid};LIVE\r\n`));
process.stdout.write(`VIEWER_PID=${process.pid};READY\r\n`);
