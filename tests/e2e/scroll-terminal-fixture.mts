if (!process.stdin.isTTY) throw new Error('Scroll fixture requires a PTY');
process.stdin.setRawMode(true);
process.stdin.resume();
const mouse = process.argv[2] === 'alternate-mouse';
const alternate = mouse || process.argv[2] === 'alternate';
if (mouse) process.stdout.write('\x1b[?1003h\x1b[?1006h');
if (alternate) {
  const enter = process.argv[3] === 'overflow' ? '\x1b[?01049h' : '\x1b[?1049h';
  process.stdout.write(enter + 'ALT FIXTURE READY\r\n');
}
else {
  for (let line = 0; line < 120; line++) process.stdout.write(`SCROLL-LINE-${line}\r\n`);
  process.stdout.write('SCROLL READY');
}
process.stdin.on('data', (data: Buffer) => {
  if (alternate && data.equals(Buffer.from([7]))) {
    if (process.argv[3] === 'overflow') {
      process.stdout.write(('padding ' + 'a'.repeat(72) + '\r\n').repeat(940));
    }
    const paragraph = process.argv[3] === 'wrapped' ? ' '+ 'abcdefghijklmnop'.repeat(12) : '';
    process.stdout.write('ALT OUTPUT START' + paragraph + '\r\n');
    for (let line = 0; line < 120; line++) process.stdout.write(`ALT-LINE-${line}\r\n`);
    process.stdout.write('ALT WHEEL READY');
  } else process.stdout.write(`INPUT:${data.toString('hex')};`);
});
