/* Повторная проверка требований в браузере на отдельной временной схеме PostgreSQL. */
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');
const { spawn, execFileSync } = require('node:child_process');
const { once } = require('node:events');
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const root = path.resolve(__dirname, '..');
const dsn = process.env.TEST_DATABASE_URL;
if (!dsn) throw new Error('Задайте TEST_DATABASE_URL для отдельной проверочной БД.');
const schema = 'pvz_browser_' + Date.now();
const database = new URL(dsn); database.searchParams.set('search_path', schema);
const base = 'http://127.0.0.1:18082';
const sql = statement => execFileSync('psql', ['-X', '--dbname', dsn, '-v', 'ON_ERROR_STOP=1', '-c', statement], {stdio:['ignore','pipe','pipe']});
const results = [];
async function check(name, run) {
 try { await run(); results.push({name, result:'PASS'}); }
 catch (err) { results.push({name, result:'FAIL', error:err.message}); }
}
(async () => {
 let server, browser, madeSchema = false;
 try {
  sql('CREATE SCHEMA ' + schema); madeSchema = true;
  server = spawn(path.join(root,'bin/pvz-server'), {cwd:root,env:{...process.env,DATABASE_URL:database.href,HTTP_ADDR:'127.0.0.1:18082'},stdio:'ignore'});
  let ready=false;
  for(let i=0;i<100;i++) {
   if(server.exitCode!==null) throw new Error('Проверочный сервер завершился при запуске.');
   try { const r=await fetch(base+'/api/auth/session'); if(r.ok){ready=true;break;} } catch (_) {}
   await new Promise(resolve=>setTimeout(resolve,100));
  }
  assert.ok(ready,'Проверочный сервер не запустился.');
  browser=await chromium.launch({executablePath:process.env.CHROME_PATH||'/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',headless:true});
  const contextOptions={viewport:{width:1512,height:982},locale:'ru-RU',timezoneId:'Europe/Moscow'};
  const adminContext=await browser.newContext(contextOptions);
  const employeeContext=await browser.newContext(contextOptions);
  async function login(context,login,password) {
   const page=await context.newPage();await page.goto(base+'/login');
   await page.getByLabel('Логин',{exact:true}).fill(login);await page.getByLabel('Пароль',{exact:true}).fill(password);
   await page.getByRole('button',{name:'Войти в систему'}).click();await page.waitForURL('**/orders');await page.locator('#records tr').first().waitFor();return page;
  }
  const adminPage=await login(adminContext,'admin','Admin-PVZ-2026');
  const employeePage=await login(employeeContext,'employee','Employee-PVZ-2026');
  async function role(role) {
   const s=await (await adminContext.request.get(base+'/api/auth/session')).json();
   const response=await adminContext.request.patch(base+'/api/users/2/role',{data:{role},headers:{'X-CSRF-Token':s.csrf_token}});
   assert.equal(response.status(),200);
  }
  await check('Кнопки и меню учитывают смену роли при обновлении списка',async()=>{
   assert.equal(await employeePage.getByRole('button',{name:'Удалить',exact:true}).count(),0);
   await role('admin');
   await employeePage.getByRole('button',{name:'Найти',exact:true}).click();
   await employeePage.waitForFunction(()=>!document.querySelector('#filters [type=submit]').disabled);
   await employeePage.waitForTimeout(300);
   assert.ok(await employeePage.getByRole('button',{name:'Удалить',exact:true}).count()>0,'После повышения роли кнопки остались правами сотрудника.');
   await role('employee');
   await employeePage.getByRole('button',{name:'Найти',exact:true}).click();
   await employeePage.waitForTimeout(300);
   assert.equal(await employeePage.getByRole('button',{name:'Удалить',exact:true}).count(),0,'После понижения роли видны кнопки удаления.');
   assert.equal(await employeePage.getByRole('link',{name:'Пользователи',exact:true}).count(),0);
  });
  await role('employee');
  await check('Пароль не попадает в URL при недоступном JavaScript',async()=>{
   const context=await browser.newContext({...contextOptions,javaScriptEnabled:false});
   try {const page=await context.newPage();await page.goto(base+'/login');await page.getByLabel('Логин',{exact:true}).fill('audit');await page.getByLabel('Пароль',{exact:true}).fill('audit-secret');await page.getByRole('button',{name:'Войти в систему'}).click();await page.waitForLoadState();assert.ok(!page.url().includes('password='),'Браузер отправил пароль в query-строке.');}finally{await context.close();}
  });
  await check('Регистрация сотрудника через форму и вход',async()=>{
   const context=await browser.newContext(contextOptions);
   try {const page=await context.newPage();await page.goto(base+'/register');await page.getByLabel('Логин',{exact:true}).fill('browser-review');await page.getByLabel('Пароль',{exact:true}).fill('Пароль123');await page.getByRole('button',{name:'Зарегистрироваться',exact:true}).click();await page.waitForURL('**/login');await page.getByText('Регистрация завершена. Войдите в систему.',{exact:true}).waitFor();await page.getByLabel('Логин',{exact:true}).fill('browser-review');await page.getByLabel('Пароль',{exact:true}).fill('Пароль123');await page.getByRole('button',{name:'Войти в систему'}).click();await page.waitForURL('**/orders');await page.locator('#records tr').first().waitFor();assert.equal(await page.getByRole('link',{name:'Пользователи',exact:true}).count(),0);}finally{await context.close();}
  });
  sql("DELETE FROM "+schema+".users WHERE login = 'browser-review'");
  await check('Пустой поиск сопровождается сообщением',async()=>{
   await adminPage.getByLabel('Поиск',{exact:true}).fill('NO-SUCH-ORDER');await adminPage.getByRole('button',{name:'Найти',exact:true}).click();await adminPage.locator('#empty').waitFor({state:'visible'});assert.equal(await adminPage.locator('#records tr').count(),0);
  });
  await check('Страница автора и последние правки',async()=>{
   await adminPage.goto(base+'/about');await adminPage.waitForFunction(()=>document.querySelector('.author-avatar').complete&&document.querySelector('.author-avatar').naturalWidth>0);
   const details=await adminPage.locator('.about-details').textContent();for(const value of ['@qqqqwwww9','17.09.2026','11.12.2026','получил опыт создания REST API'])assert.ok(details.includes(value));
   assert.equal(await adminPage.locator('.about-card .eyebrow').textContent(),'АВТОР');assert.equal(await adminPage.locator('.sidebar-bottom,.content-footer').count(),0);assert.equal(await adminPage.locator('.page-heading .muted').count(),0);
   const photo=await adminPage.request.get(base+'/static/author.jpg');assert.ok(Buffer.from(await photo.body()).equals(fs.readFileSync(path.join(root,'web/static/author.jpg'))));
   assert.equal(await adminPage.locator('.author-avatar').evaluate(img=>getComputedStyle(img).borderRadius),'50%');
   await adminPage.setViewportSize({width:390,height:844});assert.equal(await adminPage.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);await adminPage.setViewportSize(contextOptions.viewport);
  });
  // Основной браузерный сценарий также выполняется только на временной схеме.
  if(results.every(item=>item.result==='PASS')) {
   const child=spawn(process.execPath,[path.join(__dirname,'browser-check.cjs')],{cwd:root,env:{...process.env,BASE_URL:base},stdio:'inherit'});
   const [code]=await once(child,'exit');assert.equal(code,0,'Основной браузерный сценарий не пройден.');
  }
  const report={result:results.every(item=>item.result==='PASS')?'PASS':'FAIL',isolation:'Временная схема PostgreSQL, демонстрационная БД приложения не изменялась',checks:results};
  fs.writeFileSync(path.join(root,'docs/browser-audit.json'),JSON.stringify(report,null,2)+'\n');console.log(JSON.stringify(report,null,2));
  if(report.result!=='PASS')process.exitCode=1;
 } finally {
  if(browser)await browser.close();
  if(server&&server.exitCode===null){server.kill('SIGTERM');await once(server,'exit');}
  if(madeSchema)sql('DROP SCHEMA '+schema+' CASCADE');
 }
})().catch(err=>{console.error(err.message);process.exitCode=1;});
