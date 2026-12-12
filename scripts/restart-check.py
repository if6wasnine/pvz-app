"""Проверка двух запусков настоящего бинарного сервера. Использовать отдельную TEST_DATABASE_URL."""
import http.cookiejar
import json
import os
from pathlib import Path
import subprocess
import time
import urllib.parse
import urllib.error
import urllib.request

root = Path(__file__).resolve().parents[1]
dsn = os.environ.get('TEST_DATABASE_URL')
if not dsn:
    raise SystemExit('Задайте TEST_DATABASE_URL для отдельной проверочной БД.')
base = 'http://127.0.0.1:18081'
jar = http.cookiejar.CookieJar()
client = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
token = ''

def request(method, path, body=None, expected=200):
    payload = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(base + path, data=payload, method=method,
        headers={'Content-Type':'application/json', 'X-CSRF-Token':token})
    try:
        response = client.open(req, timeout=5)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        data = json.load(response)
        assert response.status == expected, (method,path,response.status,data)
        return data

def start():
    env = dict(os.environ, DATABASE_URL=dsn, HTTP_ADDR='127.0.0.1:18081')
    process = subprocess.Popen([str(root/'bin/pvz-server')], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    for _ in range(100):
        if process.poll() is not None:
            raise AssertionError('Сервер завершился при запуске')
        try:
            request('GET','/api/auth/session')
            return process
        except (OSError,ValueError):
            time.sleep(.1)
    process.terminate()
    raise AssertionError('Сервер не запустился')

def stop(process):
    process.terminate()
    process.wait(timeout=10)

process = start()
record_id = None
try:
    token = request('GET','/api/auth/session')['csrf_token']
    token = request('POST','/api/auth/login',{'login':'admin','password':'Admin-PVZ-2026'})['csrf_token']
    created = request('POST','/api/recipients',{'full_name':'Проверка перезапуска процесса','phone':'123456789'},201)['data']
    record_id = created['id']
    before = request('GET','/api/statistics')['data']
    stop(process)
    process = start()
    request('GET','/api/orders',expected=401)
    token = request('GET','/api/auth/session')['csrf_token']
    token = request('POST','/api/auth/login',{'login':'admin','password':'Admin-PVZ-2026'})['csrf_token']
    after = request('GET','/api/statistics')['data']
    assert before == after, (before,after)
    matches = request('GET','/api/recipients?q='+urllib.parse.quote('Проверка перезапуска процесса'))['data']
    assert any(item == created for item in matches), 'Запись не сохранилась'
    request('DELETE',f'/api/recipients/{record_id}')
    record_id = None
    result = {'result':'PASS','checks':['Реальный перезапуск бинарного сервера','Данные PostgreSQL сохранены','Старые сессии недействительны','Повторный seed без дубликатов'],'statistics_before_and_after':before}
    (root/'docs/restart-results.json').write_text(json.dumps(result,ensure_ascii=False,indent=2)+'\n')
    print(json.dumps(result,ensure_ascii=False,indent=2))
finally:
    if process.poll() is None:
        if record_id is not None:
            try:
                request('DELETE',f'/api/recipients/{record_id}')
            except Exception:
                pass
        stop(process)
