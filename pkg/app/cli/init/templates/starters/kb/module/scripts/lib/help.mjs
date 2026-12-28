import { readFileSync } from 'node:fs';

/** Answers `--help`, `-h` and `help` with the script's own header comment. Returns whether it did. */
export function askedForHelp(scriptUrl) {
  const args = process.argv.slice(2);
  if (args[0] !== 'help' && !args.includes('--help') && !args.includes('-h')) return false;
  const [, header] = /\/\*\*\r?\n([\s\S]*?)\r?\n \*\//.exec(readFileSync(new URL(scriptUrl), 'utf8'));
  process.stdout.write(`${header.replace(/^ \* ?/gm, '').replaceAll('*\\/', '*/')}\n`);
  return true;
}
