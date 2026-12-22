import { chromium } from 'playwright-core';
const b = await chromium.launch(), p = await b.newPage();
await p.goto(`http://localhost:${process.argv[2]}/`);
await p.click('button');
console.log('BROWSER', await p.title(), await p.textContent('button'));
await b.close();
