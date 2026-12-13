/** Скрипт для Google Таблицы «Финансовый учет». */
const TRANSACTIONS = '\u0422\u0440\u0430\u043d\u0437\u0430\u043a\u0446\u0438\u0438';
const BUDGETS = '\u0411\u044e\u0434\u0436\u0435\u0442\u044b';
const REPORT = '\u041e\u0442\u0447\u0451\u0442';

function onOpen() {
  SpreadsheetApp.getUi().createMenu('Траты')
    .addItem('Войти', 'login')
    .addItem('Отправить выбранную транзакцию', 'sendTransaction')
    .addItem('Отправить выбранный бюджет', 'sendBudget')
    .addItem('Обновить отчёт', 'refreshReport')
    .addToUi();
}

function settings_() {
  const base = PropertiesService.getScriptProperties().getProperty('API_URL');
  if (!base || !/^https:\/\//.test(base)) throw new Error('Set API_URL to a public HTTPS Gateway address in Script Properties');
  return {
    base: base.replace(/\/$/, ''),
    token: PropertiesService.getUserProperties().getProperty('TOKEN')
  };
}

function request_(path, method, body, requiresToken) {
  const config = settings_();
  if (requiresToken && !config.token) throw new Error('Log in through the Траты menu first');
  const options = {method, muteHttpExceptions: true, contentType: 'application/json', headers: {}};
  if (requiresToken) options.headers.Authorization = 'Bearer ' + config.token;
  if (body !== null) options.payload = JSON.stringify(body);
  const response = UrlFetchApp.fetch(config.base + path, options);
  const code = response.getResponseCode();
  const text = response.getContentText();
  if (code < 200 || code >= 300) throw new Error('API ' + code + ': ' + text);
  return JSON.parse(text);
}

function login() {
  const ui = SpreadsheetApp.getUi();
  const username = ui.prompt('Username').getResponseText();
  const password = ui.prompt('Password').getResponseText();
  const result = request_('/api/auth/login', 'post', {username, password}, false);
  PropertiesService.getUserProperties().setProperty('TOKEN', result.token);
  ui.alert('Logged in');
}

function selectedRow_(name) {
  const sheet = SpreadsheetApp.getActiveSheet();
  if (sheet.getName() !== name) throw new Error('Select a row on the ' + name + ' sheet');
  const row = sheet.getActiveRange().getRow();
  if (row < 2) throw new Error('Select a data row, not the header');
  return {sheet, row};
}

function sendTransaction() {
  const {sheet, row} = selectedRow_(TRANSACTIONS);
  const values = sheet.getRange(row, 1, 1, 5).getValues()[0];
  if (String(values[4]).startsWith('Saved')) throw new Error('This row was already sent');
  const date = values[3] instanceof Date
    ? Utilities.formatDate(values[3], SpreadsheetApp.getActiveSpreadsheet().getSpreadsheetTimeZone(), 'yyyy-MM-dd')
    : String(values[3]);
  try {
    const result = request_('/api/transactions', 'post', {
      amount: Number(values[0]), category: String(values[1]),
      description: String(values[2]), date
    }, true);
    sheet.getRange(row, 5).setValue('Saved, ID ' + result.id);
  } catch (error) {
    sheet.getRange(row, 5).setValue('Error: ' + error.message);
    throw error;
  }
}

function sendBudget() {
  const {sheet, row} = selectedRow_(BUDGETS);
  const values = sheet.getRange(row, 1, 1, 3).getValues()[0];
  try {
    request_('/api/budgets', 'post', {
      category: String(values[0]), limit: Number(values[1])
    }, true);
    sheet.getRange(row, 3).setValue('Saved');
  } catch (error) {
    sheet.getRange(row, 3).setValue('Error: ' + error.message);
    throw error;
  }
}

function refreshReport() {
  const sheet = SpreadsheetApp.getActiveSpreadsheet().getSheetByName(REPORT);
  const from = sheet.getRange('B1').getDisplayValue();
  const to = sheet.getRange('B2').getDisplayValue();
  const report = request_('/api/reports/summary?from=' + encodeURIComponent(from)
    + '&to=' + encodeURIComponent(to), 'get', null, true);
  sheet.getRange(4, 1, Math.max(sheet.getMaxRows() - 3, 1), 3).clearContent();
  sheet.getRange('A4:C4').setValues([['Category', 'Spent', 'Budget %']]);
  const categories = Object.keys(report.categories).sort();
  if (categories.length) sheet.getRange(5, 1, categories.length, 3).setValues(
    categories.map(category => [category, report.categories[category], report.budget_percent[category] || 0]));
  sheet.getRange('E4:F4').setValues([['Total', report.total]]);
}
