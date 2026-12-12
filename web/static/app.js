/* Клиент REST API. Пользовательский текст выводится только через textContent/value. */
'use strict';
(() => {
  const page = document.body.dataset.page;
  const $ = id => document.getElementById(id);
  let session, editingID = null, recipientItems = [], requestVersion = 0;
  const statusNames = {in_pvz: 'В ПВЗ', issued: 'Выдан'};
  const roleNames = {employee: 'Сотрудник', admin: 'Администратор'};
  const isAdmin = () => session?.user?.role === 'admin';
  function notice(message, error = false) {
    const box = $('notice');
    box.textContent = message;
    box.classList.toggle('error', error);
    box.hidden = false;
  }
  async function api(path, method = 'GET', body) {
    const headers = {Accept: 'application/json'};
    if (method !== 'GET') headers['X-CSRF-Token'] = session.csrf_token;
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    let response;
    try { response = await fetch('/api' + path, {method, headers, credentials: 'same-origin', body: body === undefined ? undefined : JSON.stringify(body)}); }
    catch (_) { throw new Error('Нет связи с сервером. Проверьте подключение и повторите действие.'); }
    let result;
    try { result = await response.json(); } catch (_) { throw new Error('Не удалось прочитать ответ сервера. Повторите действие.'); }
    if (!response.ok) {
      if (response.status === 401 && page !== 'login' && page !== 'register') location.assign('/login');
      if (response.status === 403 && path !== '/auth/session' && session?.authenticated) await refreshSession();
      throw new Error(result.error || 'Не удалось выполнить операцию.');
    }
    return result;
  }
  // При смене роли обновляем и меню, и действия, в том числе в активной вкладке.
  async function refreshSession() {
    const latest = await api('/auth/session');
    if (!latest.authenticated) { location.assign('/login'); return false; }
    if (latest.user.role !== session.user.role || latest.user.id !== session.user.id) {
      location.reload(); return false;
    }
    session = latest;
    return true;
  }
  async function busy(button, action) {
    button.disabled = true;
    try { await action(); } catch (error) { notice(error.message, true); }
    finally { button.disabled = false; }
  }
  function node(tag, text, className) {
    const element = document.createElement(tag);
    if (text !== undefined) element.textContent = String(text);
    if (className) element.className = className;
    return element;
  }
  function cell(row, text) { const td = node('td', text); row.append(td); return td; }
  function action(label, className, callback) {
    const button = node('button', label, className);
    button.type = 'button';
    button.addEventListener('click', () => busy(button, callback));
    return button;
  }
  function date(value) {
    if (!value) return '—';
    return new Intl.DateTimeFormat('ru-RU', {day:'2-digit', month:'2-digit', year:'numeric', hour:'2-digit', minute:'2-digit', timeZone:'Europe/Moscow'}).format(new Date(value));
  }
  function hideEditor() { $('editor').hidden = true; editingID = null; $('record-form').reset(); }
  async function loadRecipients() {
    const result = await api('/recipients?sort=full_name&direction=asc');
    recipientItems = result.data;
    const select = $('recipient-id'); select.replaceChildren();
    const placeholder = node('option', 'Выберите получателя'); placeholder.value = ''; select.append(placeholder);
    for (const recipient of recipientItems) {
      const option = node('option', `${recipient.full_name} · ${recipient.phone} · ID ${recipient.id}`);
      option.value = recipient.id; select.append(option);
    }
  }
  async function showEditor(item = null) {
    if (page === 'orders') {
      await loadRecipients();
      if (!recipientItems.length) { notice('Сначала добавьте получателя в разделе «Получатели».', true); return; }
    }
    editingID = item?.id ?? null;
    $('record-form').reset();
    $('editor-title').textContent = item ? (page === 'orders' ? 'Редактирование заказа' : 'Редактирование получателя') : (page === 'orders' ? 'Регистрация поступления' : 'Добавление получателя');
    if (item) {
      if (page === 'orders') { $('order-number').value = item.order_number; $('recipient-id').value = item.recipient_id; }
      else { $('full-name').value = item.full_name; $('phone').value = item.phone; }
    }
    $('editor').hidden = false;
    $('editor').scrollIntoView({behavior: 'smooth', block: 'center'});
    (page === 'orders' ? $('order-number') : $('full-name')).focus();
  }
  async function removeItem(item) {
    const label = page === 'orders' ? `заказ «${item.order_number}»` : `получателя «${item.full_name}» (ID ${item.id})`;
    if (!window.confirm(`Удалить ${label}? Подтвердите удаление записи.`)) return;
    const result = await api(`/${page}/${item.id}`, 'DELETE');
    if (editingID === item.id) hideEditor();
    await loadList(); notice(result.message);
  }
  function renderOrders(items) {
    const tbody = $('records'); tbody.replaceChildren();
    for (const item of items) {
      const row = node('tr'); cell(row, item.order_number);
      const recipient = cell(row, item.recipient.full_name);
      recipient.append(node('small', item.recipient.phone));
      const status = cell(row); status.append(node('span', statusNames[item.status], `badge ${item.status}`));
      cell(row, date(item.received_at)); cell(row, date(item.issued_at));
      const actions = node('div', undefined, 'actions');
      actions.append(action('Изменить', 'quiet', () => showEditor(item)));
      if (item.status === 'in_pvz') actions.append(action('Выдать', 'issue-button', async () => {
        const result = await api(`/orders/${item.id}/issue`, 'POST'); await loadList(); notice(result.message);
      }));
      if (isAdmin()) actions.append(action('Удалить', 'danger', () => removeItem(item)));
      cell(row).append(actions); tbody.append(row);
    }
  }
  function renderRecipients(items) {
    const tbody = $('records'); tbody.replaceChildren();
    for (const item of items) {
      const row = node('tr'); cell(row, item.id); cell(row, item.full_name); cell(row, item.phone);
      const actions = node('div', undefined, 'actions'); actions.append(action('Изменить', 'quiet', () => showEditor(item)));
      if (isAdmin()) actions.append(action('Удалить', 'danger', () => removeItem(item)));
      cell(row).append(actions); tbody.append(row);
    }
  }
  async function loadList() {
    const version = ++requestVersion;
    if (!await refreshSession()) return;
    const params = new URLSearchParams(new FormData($('filters')));
    const result = await api(`/${page}?${params}`);
    if (version !== requestVersion) return;
    (page === 'orders' ? renderOrders : renderRecipients)(result.data);
    $('result-count').textContent = `Найдено: ${result.data.length}`;
    $('empty').hidden = result.data.length > 0;
  }
  function initList() {
    $('add').addEventListener('click', () => busy($('add'), () => showEditor()));
    $('close-editor').addEventListener('click', hideEditor);
    $('cancel-edit').addEventListener('click', hideEditor);
    $('filters').addEventListener('submit', event => { event.preventDefault(); busy($('filters').querySelector('[type=submit]'), loadList); });
    $('filters').addEventListener('reset', () => { setTimeout(() => loadList().catch(error => notice(error.message, true)), 0); });
    $('record-form').addEventListener('submit', event => {
      event.preventDefault();
      const input = page === 'orders' ? {order_number:$('order-number').value, recipient_id:Number($('recipient-id').value)} : {full_name:$('full-name').value, phone:$('phone').value};
      const key = editingID;
      busy($('record-form').querySelector('[type=submit]'), async () => {
        const result = await api(`/${page}${key === null ? '' : '/' + key}`, key === null ? 'POST' : 'PUT', input);
        hideEditor(); await loadList(); notice(result.message);
      });
    });
  }
  async function loadStatistics() {
    if (!await refreshSession()) return;
    const {data} = await api('/statistics');
    $('total-orders').textContent = data.total_orders; $('in-pvz').textContent = data.in_pvz;
    $('issued').textContent = data.issued; $('total-users').textContent = data.total_users;
    for (const [prefix, count] of [['in-pvz', data.in_pvz], ['issued', data.issued]]) {
      const percentage = data.total_orders ? count / data.total_orders * 100 : 0;
      $(prefix + '-share').textContent = `${count} · ${percentage.toFixed(1).replace('.', ',')} %`;
      $(prefix + '-bar').value = percentage;
    }
    $('stats-empty').hidden = data.total_orders > 0;
  }
  async function loadUsers() {
    if (!await refreshSession()) return;
    const {data} = await api('/users'); const tbody = $('records'); tbody.replaceChildren();
    $('result-count').textContent = `Всего: ${data.length}`; $('empty').hidden = data.length > 0;
    for (const user of data) {
      const row = node('tr'); cell(row, user.id); cell(row, user.login); cell(row, roleNames[user.role]);
      const form = node('form', undefined, 'role-editor'); const select = node('select');
      select.setAttribute('aria-label', `Роль пользователя ${user.login}`);
      for (const [value, name] of Object.entries(roleNames)) { const option = node('option', name); option.value = value; select.append(option); }
      select.value = user.role;
      const button = node('button', 'Сохранить', 'secondary'); button.type = 'submit'; form.append(select, button);
      form.addEventListener('submit', event => {
        event.preventDefault(); busy(button, async () => {
          const result = await api(`/users/${user.id}/role`, 'PATCH', {role:select.value});
          if (user.id === session.user.id && select.value !== 'admin') { location.assign('/orders'); return; }
          await loadUsers(); notice(result.message);
        });
      });
      cell(row).append(form); tbody.append(row);
    }
  }
  async function init() {
    session = await api('/auth/session');
    if (page === 'login' || page === 'register') {
      const flash = sessionStorage.getItem('pvz-message');
      if (flash) { notice(flash); sessionStorage.removeItem('pvz-message'); }
      $('auth-form').addEventListener('submit', event => {
        event.preventDefault(); busy($('auth-form').querySelector('[type=submit]'), async () => {
          const result = await api(`/auth/${page}`, 'POST', {login:$('login').value, password:$('password').value});
          if (page === 'register') { sessionStorage.setItem('pvz-message', result.message); location.assign('/login'); }
          else location.assign('/orders');
        });
      }); return;
    }
    if (!session.authenticated) { location.assign('/login'); return; }
    $('logout').addEventListener('click', () => busy($('logout'), async () => { await api('/auth/logout', 'POST'); location.assign('/login'); }));
    if (page === 'orders' || page === 'recipients') { initList(); await loadList(); }
    if (page === 'statistics') { $('refresh').addEventListener('click', () => busy($('refresh'), loadStatistics)); await loadStatistics(); }
    if (page === 'users') await loadUsers();
    window.addEventListener('focus', async () => {
      try {
        await refreshSession();
      } catch (error) { notice(error.message, true); }
    });
  }
  init().catch(error => notice(error.message, true));
})();
