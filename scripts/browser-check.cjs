/* Проверка браузерного интерфейса и скриншоты. Playwright — только инструмент проверки. */
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const base = process.env.BASE_URL || 'http://127.0.0.1:8080';
const output = path.resolve(__dirname, '../docs/screenshots');
(async () => {
 fs.mkdirSync(output, {recursive:true});
 const browser = await chromium.launch({executablePath:process.env.CHROME_PATH || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', headless:true});
 const context = await browser.newContext({viewport:{width:1512,height:982},locale:'ru-RU',timezoneId:'Europe/Moscow'});
 const page = await context.newPage(); const errors = [];
 page.on('pageerror', err => errors.push(err.message));
 page.on('console', message => { if (message.type() === 'error') errors.push(message.text()); });
 const shot = async name => page.screenshot({path:path.join(output,name+'.png'),fullPage:true});
 const login = async (name,password) => {
  await page.goto(base+'/login');
  await page.getByLabel('Логин', {exact:true}).fill(name);
  await page.getByLabel('Пароль', {exact:true}).fill(password);
  await page.getByRole('button',{name:'Войти в систему'}).click();
  await page.waitForURL('**/orders'); await page.locator('#records tr').first().waitFor();
 };
 try {
  await page.goto(base+'/login'); await page.locator('#auth-form').waitFor(); await shot('01-login');
  await page.goto(base+'/register'); await shot('02-register');
  await login('admin','Admin-PVZ-2026'); await shot('03-orders-admin');
  await page.getByRole('button',{name:'Зарегистрировать поступление'}).click();
  await page.locator('#editor').waitFor({state:'visible'}); await page.locator('#recipient-id option').nth(1).waitFor({state:'attached'}); await shot('04-order-form');
  await page.getByRole('button',{name:'Отмена',exact:true}).click();
  await page.getByLabel('Поиск',{exact:true}).fill('Иванов');
  await page.getByLabel('Статус',{exact:true}).selectOption('in_pvz');
  await page.getByLabel('Сортировать по').selectOption('order_number');
  await page.getByLabel('Порядок',{exact:true}).selectOption('desc');
  await page.getByRole('button',{name:'Найти',exact:true}).click();
  await page.waitForFunction(()=>document.querySelector('#result-count').textContent==='Найдено: 1');
  assert.equal(await page.locator('#records tr').count(),1); await shot('05-orders-filter');
  await page.goto(base+'/recipients'); await page.locator('#records tr').first().waitFor(); await shot('06-recipients');
  // Добавление, XSS, редактирование и удаление через настоящие формы.
  const marker = 'Браузер <img src=x onerror=alert(1)>';
  await page.getByRole('button',{name:'Добавить получателя'}).click();
  await page.getByLabel('ФИО',{exact:true}).fill(marker); await page.getByLabel('Телефон',{exact:true}).fill('+7 999 555-00-11');
  await page.locator('#record-form').getByRole('button',{name:'Сохранить',exact:true}).click();
  await page.getByText('Получатель добавлен.',{exact:true}).waitFor();
  let row = page.locator('#records tr').filter({hasText:marker}); await row.waitFor();
  assert.equal(await row.locator('img').count(),0);
  await row.getByRole('button',{name:'Изменить'}).click();
  await page.getByLabel('ФИО',{exact:true}).fill('Браузерная проверка');
  await page.locator('#record-form').getByRole('button',{name:'Сохранить',exact:true}).click();
  await page.getByText('Получатель обновлён.',{exact:true}).waitFor();
  row = page.locator('#records tr').filter({hasText:'Браузерная проверка'});
  // Отмена подтверждения сохраняет запись.
  page.once('dialog',dialog=>dialog.dismiss()); await row.getByRole('button',{name:'Удалить'}).click(); assert.equal(await row.count(),1);
  page.once('dialog',dialog=>dialog.accept()); await row.getByRole('button',{name:'Удалить'}).click();
  await page.getByText('Получатель удалён.',{exact:true}).waitFor();
  await page.goto(base+'/statistics'); await page.waitForFunction(()=>document.querySelector('#total-orders').textContent!=='—'); await shot('07-statistics');
  await page.goto(base+'/users'); await page.locator('#records tr').first().waitFor(); await shot('08-users');
  await page.goto(base+'/about'); await page.getByRole('heading',{name:'Мухин Захар Алексеевич'}).waitFor(); await shot('09-about');
  await page.goto(base+'/unknown-page'); await shot('10-not-found');
  await page.goto(base+'/orders'); await page.getByRole('button',{name:'Выйти',exact:true}).click(); await page.waitForURL('**/login');
  await login('employee','Employee-PVZ-2026');
  assert.equal(await page.getByRole('button',{name:'Удалить',exact:true}).count(),0);
  assert.equal(await page.getByRole('link',{name:'Пользователи',exact:true}).count(),0); await shot('11-orders-employee');
  await page.goto(base+'/users'); assert.match(await page.locator('body').textContent(),/Доступ запрещён/);
  await page.goto(base+'/orders'); await page.setViewportSize({width:390,height:844});
  await page.locator('#records tr').first().waitFor(); await shot('12-orders-mobile');
  await page.setViewportSize({width:1512,height:982});
  await page.getByRole('button',{name:'Выйти',exact:true}).click(); await page.waitForURL('**/login');
  // Неверный пароль проверяется через форму; ожидаемое 401 не считаем ошибкой JS.
  await page.getByLabel('Логин',{exact:true}).fill('employee'); await page.getByLabel('Пароль',{exact:true}).fill('wrong');
  await page.getByRole('button',{name:'Войти в систему'}).click(); await page.getByText('Неверный логин или пароль.',{exact:true}).waitFor(); await shot('13-login-error');
  const unexpected = errors.filter(x=>!x.includes('401')&&!x.includes('403')&&!x.includes('404'));
  assert.deepEqual(unexpected,[]);
  const report = {result:'PASS',base,screenshots:13,checks:['Вход и выход','Поиск + статус + сортировка','Добавление и редактирование через форму','XSS выводится текстом','Подтверждение и отмена удаления','Статистика','Роли и видимость действий','Страница автора','404','Мобильная ширина 390px','Ошибка пароля'],javascriptErrors:unexpected};
  fs.writeFileSync(path.resolve(output,'../browser-results.json'),JSON.stringify(report,null,2)+'\n'); console.log(JSON.stringify(report,null,2));
 } finally { await browser.close(); }
})().catch(err=>{console.error(err);process.exit(1);});
