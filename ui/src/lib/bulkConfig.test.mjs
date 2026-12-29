import { test } from "node:test";
import assert from "node:assert/strict";
import { parseBulkConfig } from "./bulkConfig.ts";

test("dotenv blocks preserve literal values, equals signs, empty values, and URL fragments", () => {
 assert.deepEqual(parseBulkConfig('# comment\r\nexport URL=https://example.com/#part\r\nTOKEN=a=b=c\nEMPTY=\nNAME=hello # comment\nREF=${TOKEN}'), [
  {key:"URL",value:"https://example.com/#part"}, {key:"TOKEN",value:"a=b=c"}, {key:"EMPTY",value:""}, {key:"NAME",value:"hello"}, {key:"REF",value:"${TOKEN}"}
 ]);
});
test("quoted multiline and escaped values", () => {
 assert.deepEqual(parseBulkConfig('KEY="first\nsecond"\nESC="a\\nb\\"c" # note\nSINGLE=\'a\\nb # literal\''), [
  {key:"KEY",value:"first\nsecond"}, {key:"ESC",value:'a\nb"c'}, {key:"SINGLE",value:'a\\nb # literal'}
 ]);
});
test("invalid batches are rejected without echoing values", () => {
 for (const source of ['not-a-key=private-value', 'KEY=private-value\nKEY=other', 'KEY="private-value', 'KEY="private-value" junk', '# empty']) {
  assert.throws(() => parseBulkConfig(source), error => !error.message.includes("private-value"));
 }
});
test("special object keys and batch limits", () => {
 assert.deepEqual(Object.fromEntries(parseBulkConfig('__proto__=literal').map(e => [e.key,e.value])), JSON.parse('{"__proto__":"literal"}'));
 assert.throws(() => parseBulkConfig(Array.from({length:501},(_,i)=>`K${i}=v`).join('\n')), /500/);
});
test("multiline quotes preserve trailing spaces and escaped quotes at line endings", () => {
 assert.deepEqual(parseBulkConfig('KEY="first  \nsecond"'), [{key:"KEY",value:"first  \nsecond"}]);
 assert.deepEqual(parseBulkConfig('KEY="first\\"\nsecond"'), [{key:"KEY",value:'first"\nsecond'}]);
});
