// A full-screen PTY application whose absolute cursor moves expose mismatched grids.
if (!process.stdin.isTTY) throw new Error('Shared size fixture requires a PTY');
process.stdin.setRawMode(true);
process.stdin.resume();
function redraw() {
  const cols = process.stdout.columns;
  const rows = process.stdout.rows;
  let output = '\x1b[?1049h\x1b[2J\x1b[H';
  for (let row = 1; row <= rows; row++) {
    output += `\x1b[${row};1HROW ${row} / ${rows} COLS ${cols}`;
  }
  process.stdout.write(output + '\x1b[H');
}
process.stdout.on('resize', redraw);
process.stdin.on('data', redraw);
redraw();
