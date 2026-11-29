import { chromium } from '../../webmux/node_modules/playwright-core/index.mjs';
import { writeFileSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
const [base, socket, output, stage] = process.argv.slice(2);
if (!base.startsWith('http://127.0.0.1:') || !socket.startsWith('/tmp/wmx464-ui-')) throw Error('fixture scope mismatch');
const browser = await chromium.launch({ executablePath: '/bin/google-chrome', headless: true });
const page = await browser.newPage({ viewport: { width: 1280, height: 900 } });
const posts = [];
page.on('request', r => { if (r.method() === 'POST' && r.url().endsWith('/reconnect')) posts.push(r.postData()); });
const errors=[];page.on('pageerror',e=>errors.push(e.message));
const result={stage,posts,errors};
try {
 await page.goto(base, { waitUntil: 'networkidle' });
 await page.getByText('fixture / External review fixture', {exact:true}).first().waitFor();
 if (stage === 'initial') {
  await page.getByTitle('Reconnect viewer transport', {exact:true}).click();
  await page.getByRole('dialog').getByRole('heading',{name:'Review external session'}).waitFor();
  if(posts.length) throw Error('reconnect dispatched before owner review');
  await page.screenshot({path: output+'/review.png'});
  await page.getByRole('button',{name:'Cancel',exact:true}).click();
  if(posts.length) throw Error('cancel mutated viewer');
  await page.getByTitle('Reconnect viewer transport', {exact:true}).click();
  const [attached] = await Promise.all([page.waitForResponse(r=>r.url().endsWith('/reconnect')&&r.request().method()==='POST'),page.getByRole('button',{name:'Attach reviewed session',exact:true}).click()]);
  if(attached.status()!==200) throw Error('reviewed attachment failed');
  await page.getByRole('dialog').waitFor({state:'hidden'});
  if(posts.length!==1 || !JSON.parse(posts[0]).externalSelection) throw Error('missing reviewed selection');
  execFileSync('tmux',['-N','-S',socket,'detach-client','-s','kept']);
  await page.getByTitle('Reconnect viewer transport', {exact:true}).waitFor();
  result.beforeSecond=await (await page.request.get(base+'/api/session-external-attachments/6df50473-7bd9-40e5-ab9b-54152dfe1842')).json();
  const [again]=await Promise.all([page.waitForResponse(r=>r.url().endsWith('/reconnect')&&r.request().method()==='POST'),page.getByTitle('Reconnect viewer transport', {exact:true}).click()]);
  if(again.status()!==200) throw Error('approved reconnect failed');
  if(posts.length!==2 || JSON.parse(posts[1]).externalSelection) throw Error('approved reconnect fabricated another review');
 }
 const sessions = await (await page.request.get(base+'/api/sessions')).json();
 if(sessions.length!==1||sessions[0].title!=='External review fixture') throw Error('window identity changed');
 const preview=await (await page.request.get(base+'/api/session-external-attachments/'+sessions[0].id)).json();
 if(preview.status!=='approved') throw Error('binding not retained');
 result.sessionID=sessions[0].id;result.approved=true;
 await page.locator('.xterm-screen').click();
 const marker='browser-'+stage+'-input';await page.keyboard.type(marker);await page.keyboard.press('Enter');
 await page.waitForFunction(()=>true);
 const deadline=Date.now()+10000;let text='';
 while(Date.now()<deadline){text=execFileSync('tmux',['-N','-S',socket,'capture-pane','-p','-t','kept:0.0'],{encoding:'utf8'});if(text.includes(marker))break;await new Promise(r=>setTimeout(r,20));}
 if(!text.includes(marker))throw Error('browser input did not reach native provider');
 result.nativeInput=true;
 await page.screenshot({path: output+'/'+stage+'.png'});
 if(errors.length)throw Error('browser errors: '+errors.join(';'));
 result.passed=true;
} finally { result.pageText=await page.locator('body').innerText();result.apiSessions=await (await page.request.get(base+'/api/sessions')).json();await page.screenshot({path:output+'/'+stage+'-last.png'}); writeFileSync(output+'/'+stage+'-browser.json',JSON.stringify(result,null,2)+'\n');await browser.close(); }
