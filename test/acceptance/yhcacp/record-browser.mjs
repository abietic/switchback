import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { promisify } from 'node:util';

const [modulePath, origin, out, lima, vm] = process.argv.slice(2);
assert.match(origin, /^http:\/\/127\.0\.0\.1:[0-9]+$/);
const { chromium } = await import(pathToFileURL(modulePath).href);
const delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const marks = [];
const commands = [];
const profile = 'deepseek-yhc-first-report-v1';
const reworkMarker = 'REWORK-RESEARCH-REPORT';
let taskId;
let closeReady;
let closeProof;
const closeRequests = [];
let first;
let second;

async function gate(stage, timeout = 120000) {
  const end = performance.now() + timeout;
  while (performance.now() < end) {
    const log = await readFile(join(out, 'lima-run.log'), 'utf8').catch(() => '');
    if (log.includes('acceptance aborted by runner')) throw new Error('Lima runner failed at ' + stage);
    for (const line of log.split('\n')) {
      if (!line.startsWith('browser-gate ')) continue;
      try {
        const info = JSON.parse(line.slice(13));
        if (info.stage === stage) return info;
      } catch { /* wait for the complete log line */ }
    }
    await delay(200);
  }
  throw new Error('Missing Lima gate ' + stage);
}
const listener = await gate('listen');
const namedReports = listener.named_reports === true;
const apiMigration = listener.api_migration === true;
const taskTitle = apiMigration ? '接口迁移检查报告' : 'lets-quant 研究报告';
const reportHeading = apiMigration ? taskTitle : /lets-quant/i;
const initialMarker = apiMigration ? 'OFFLINE-API-MIGRATION-INITIAL-REPORT' : 'OFFLINE-LETS-QUANT-INITIAL-REPORT';
assert.match(listener.guest_evidence, /^\/var\/lib\/switchback-engine\/switchback-first-report-stub-[a-z0-9_]+$/);

async function signal(name) {
  assert.ok(['browser-completed', 'browser-close-retried'].includes(name));
  await promisify(execFile)(lima, ['shell', '--workdir', '/', vm, 'sudo', '-n', 'touch',
    listener.guest_evidence + '/control/' + name], { timeout: 15000 });
}
async function mark(name, ms = 2200) {
  marks.push({ name, seconds: Math.round((performance.now() - started) / 100) / 10 });
  console.log(name);
  if (ms) await delay(ms);
}
async function screenshot(name) {
  await page.screenshot({ path: join(out, 'screenshots', name + '.png') });
}

await mkdir(join(out, 'video'), { recursive: true });
const browser = await chromium.launch({
  headless: false,
  args: ['--no-proxy-server', '--disable-background-networking', '--disable-component-update', '--disable-sync',
    '--no-first-run', '--disable-default-apps'],
});
function recordingContext(width, height) {
  return browser.newContext({
    viewport: { width, height },
    locale: 'zh-CN', timezoneId: 'Asia/Shanghai',
    serviceWorkers: 'block',
    recordVideo: { dir: join(out, 'video'), size: { width, height } },
  });
}
let context = await recordingContext(1440, 900);
if (listener.close_session) {
  await context.addInitScript(() => {
    const fetch = window.fetch.bind(window);
    window.fetch = async (input, init) => {
      const faultKey = 'switchback-test-drop-close-response';
      const drop = init?.method === 'POST' && typeof input === 'string' && sessionStorage.getItem(faultKey) === input;
      if (drop) sessionStorage.removeItem(faultKey);
      const response = await fetch(input, init);
      // Use the real browser request and credentials, but do not deliver the
      // first successful response to the workbench.
      if (drop && response.ok) {
        sessionStorage.setItem('switchback-test-first-close-response',await response.text());
        throw new TypeError('Simulated lost close response');
      }
      return response;
    };
  });
}
let blockedOtherPosts = 0;
let routeFailure;
await context.route('**/*', async (route) => {
  try {
    const request = route.request();
    const url = new URL(request.url());
    if (url.origin !== origin) return route.abort();
    if (request.method() === 'GET' || request.method() === 'HEAD') return route.continue();
    if (closeReady && request.method() === 'POST' && url.pathname === '/api/v1/worker-sessions/' + closeReady.session + '/close') {
      assert.ok(closeRequests.length < 2, 'expected only the initial close and the explicit retry');
      const closeRequest = request.postDataJSON();
      assert.deepEqual(Object.keys(closeRequest).sort(), ['expected_session_revision','idempotency_key']);
      assert.match(closeRequest.idempotency_key,/^web-/);
      assert.equal(closeRequest.expected_session_revision,closeReady.revision);
      closeRequests.push(request.postData());
      if (closeRequests.length === 2) assert.equal(closeRequests[1],closeRequests[0]);
      return await route.continue();
    }
    const action = ['create', 'rework', 'accept'][commands.length];
    const target = action === 'create' ? undefined : action === 'rework' ? first : second;
    const path = action === 'create' ? '/api/v1/tasks' : target && `/api/v1/tasks/${target.task_id}/${action}`;
    if (!action || request.method() !== 'POST' || url.pathname !== path) {
      blockedOtherPosts++;
      return route.abort();
    }
    const payload = request.postDataJSON();
    assert.match(payload.idempotency_key, /^web-task-/);
    if (action === 'create') {
      assert.equal(payload.schema_version, 'gateway.direct_task_input.v1');
      assert.equal(payload.agent_profile_id, profile);
      assert.equal(payload.title, taskTitle);
    } else {
      assert.equal(payload.schema_version, 'gateway.task_command.v1');
      assert.equal(payload.expected_task_revision, target.revision);
      if (action === 'rework') {
        assert.ok(payload.message.startsWith(reworkMarker + '\n'));
        assert.equal(payload.target_artifact_id, target.artifact_id);
        assert.ok(!payload.message.includes(target.artifact_id));
      }
    }
    commands.push({ action, revision: payload.expected_task_revision, target_artifact_id: payload.target_artifact_id });
    await route.continue();
  } catch (error) {
    routeFailure = error;
    await route.abort().catch(() => {});
  }
});
const started = performance.now();
let page = await context.newPage();
page.setDefaultTimeout(25000);
function controls(view) {
  const workbench = view.getByRole('region', { name: 'Artifact workbench' });
  return {
    workbench,
    conversations: view.getByRole('navigation', { name: 'Conversation turns' }),
    version: workbench.getByLabel('Delivery version'),
    series: workbench.getByLabel('Report series'),
    requestForArtifact: workbench.getByRole('button', { name: 'Request changes for this artifact', exact: true }),
    row: view.getByRole('row').filter({ hasText: taskTitle }),
  };
}
let { workbench, conversations, version, series, requestForArtifact, row } = controls(page);

async function showExecution(round, label) {
  await conversations.getByRole('button', { name: label }).click();
  const turn = page.getByRole('region', { name: 'Agent turn ' + round.turn_id });
  const execution = turn.locator('details.turn-execution');
  await execution.locator('summary').click();
  await execution.getByText(round.run_id, { exact: true }).waitFor();
  await execution.getByText(round.turn_id, { exact: true }).waitFor();
}

async function verifyProvenance(scope, checksum) {
  const details = scope.locator("details.studio-provenance").filter({ hasText: checksum });
  await details.waitFor();
  if (!await details.getAttribute("open").then((value) => value !== null)) {
    await details.locator("summary").click();
  }
  await details.getByText(checksum, { exact: true }).waitFor();
}

async function reopenCompletedTask(row, taskId) {
  await page.goto(origin + '/tasks', { waitUntil: 'domcontentloaded' });
  await page.getByRole('button', { name: 'Completed', exact: true }).click();
  await row.getByText('completed', { exact: true }).waitFor();
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.getByRole('button', { name: 'Completed', exact: true }).click();
  await row.getByText('completed', { exact: true }).waitFor();

  // An in-flight index response from before reload can lose its body on navigation.
  const response = await context.request.get(origin + '/api/v1/views/task_summary/index');
  assert.equal(response.status(), 200);
  const matches = (await response.json()).data.tasks.filter(task => task.task_id === taskId);
  assert.equal(matches.length, 1);
  assert.equal(matches[0].status, 'completed');
  return matches[0];
}

async function verifyMetricTable(scope, target) {
  if (!target.metric_table) return;
  const table = scope.getByRole('table', { name: '冻结数据表', exact: true });
  await table.waitFor();
  const rows = await table.getByRole('row').evaluateAll(rows =>
    rows.map(row => Array.from(row.cells, cell => cell.textContent)));
  assert.deepEqual(rows, target.metric_table, 'cells of frozen artifact ' + target.artifact_id);
}

async function compareFrozenReports() {
  await workbench.getByLabel('Compare with').selectOption(first.artifact_id);
  const comparison = workbench.getByRole('region', { name: 'Report version comparison' });
  const baseline = comparison.getByRole('region', { name: 'Comparison version' });
  const revised = comparison.getByRole('region', { name: 'Selected version' });
  await verifyProvenance(baseline, first.checksum);
  await verifyProvenance(revised, second.checksum);
  await baseline.getByRole('heading', { name: reportHeading }).waitFor();
  await revised.getByRole('heading', { name: reportHeading }).waitFor();
  await verifyMetricTable(baseline, first);
  await verifyMetricTable(revised, second);
  const baselineBody = await baseline.locator('.report-markdown').innerText();
  const revisedBody = await revised.locator('.report-markdown').innerText();
  assert.ok(baselineBody.trim() && revisedBody.trim());
  assert.notEqual(baselineBody, revisedBody);
  return { comparison, baselineBody, revisedBody };
}

async function clickReview(target, scope = workbench) {
  const wanted = '/api/v1/tasks/' + target.task_id + '/artifacts/' + target.artifact_id + '/delivery-review';
  const response = page.waitForResponse((r) => r.url() === origin + wanted && r.request().method() === 'GET');
  await scope.getByRole('button', { name: 'Check Argus review', exact: true }).click();
  const reply = await response;
  assert.equal(reply.status(), 200);
  const receipt = await reply.json();
  assert.equal(receipt.expected_task_revision, target.revision);
  assert.equal(receipt.artifact_id, target.artifact_id);
  assert.equal(receipt.worker_run_id, target.run_id);
  assert.equal("sha256:" + receipt.artifact_sha256, target.checksum);
  return receipt;
}
const versionIDs = () => version.locator('option').evaluateAll(options => options.map(option => option.value));

async function selectTargetSeries(...artifacts) {
  if (namedReports) await series.selectOption('B');
  assert.deepEqual(await versionIDs(), artifacts.map(artifact => artifact.artifact_id));
}

function compactReceipt(receipt) {
  const { artifact_id, artifact_sha256, worker_run_id, expected_task_revision, review_run_id, verdict } = receipt;
  return { artifact_id, artifact_sha256, worker_run_id, expected_task_revision, review_run_id, verdict };
}

async function checkSibling(sibling) {
  await series.selectOption('A');
  assert.deepEqual(await versionIDs(), [sibling.artifact_id]);
  assert.equal(await workbench.getByLabel('Compare with').count(), 0);
  await workbench.getByRole('heading', { name: 'Independent report A', exact: true }).waitFor();
  await verifyProvenance(workbench, sibling.checksum);
  await verifyMetricTable(workbench, sibling);
  const receipt = await clickReview(sibling);
  assert.equal(receipt.verdict, 'passed');
  assert.deepEqual(receipt.findings, []);
  await workbench.getByText('Argus review passed.', { exact: true }).waitFor();
  return receipt;
}

async function verifyArchivedReviews(firstReceipt, secondReceipt) {
  for (const [side, round, receipt] of [
    ['Comparison version', first, firstReceipt], ['Selected version', second, secondReceipt],
  ]) {
    const scope = workbench.getByRole('region', { name: side, exact: true });
    assert.deepEqual(await clickReview(round, scope), receipt);
    await scope.getByText(receipt.verdict === 'passed' ? 'Argus review passed.' : 'Argus requested rework.',
      { exact: true }).waitFor();
    for (const finding of receipt.findings) await scope.getByText(finding.code, { exact: true }).waitFor();
    assert.equal(await scope.locator('.studio-review li').count(), receipt.findings.length);
  }
}
function commandResponse(action, target) {
  return page.waitForResponse((r) => r.url() === origin + '/api/v1/tasks/' + target.task_id + '/' + action &&
    r.request().method() === 'POST');
}
async function verifyReply(promise, action, target) {
  const response = await promise;
  assert.equal(response.status(), 202);
  const result = await response.json();
  assert.equal(result.status, 'accepted');
  assert.equal(result.view_ref, '/api/v1/views/task_summary/' + target.task_id);
  await writeFile(join(out, action + '-response.json'), JSON.stringify(result) + '\n', { mode: 0o600 });
}
const video = page.video();
try {
  await page.goto(origin + '/tasks', {waitUntil: 'domcontentloaded'});
  await page.getByRole('radio', { name: '浅色主题' }).check();
  await page.getByText('No tasks match this view.', {exact: true}).waitFor();
  await mark('Task 列表与实时投影');
  await page.getByRole('button', { name: 'Create task', exact: true }).click();
  await page.getByLabel('Title').fill(taskTitle);
  const goal = namedReports ? 'Deliver two independent named reports A and B together.' : 'Deliver the first frozen research report.';
  await page.getByLabel('Goal').fill(initialMarker + '. ' + goal);
  await page.getByLabel('Agent').selectOption(profile);
  await mark('在网页选择 YHC 并填写任务');
  await screenshot('00-create-yhc-task');
  const createReply = page.waitForResponse((reply) => reply.url() === origin + '/api/v1/tasks' && reply.request().method() === 'POST');
  await page.getByRole('button', { name: 'Create', exact: true }).click();
  const creation = await createReply;
  assert.equal(creation.status(), 202);
  const created = await creation.json();
  assert.equal(created.status, 'accepted');
  assert.match(created.view_ref, /^\/api\/v1\/views\/task_summary\/task-[a-z0-9]+$/);
  taskId = created.view_ref.split('/').at(-1);
  first = await gate('first', listener.recover_worker ? 240000 : 120000);
  const sibling = first.sibling;
  assert.equal(Boolean(sibling), namedReports);
  if (sibling) {
    assert.equal(sibling.run_id, first.run_id);
    assert.equal(sibling.turn_id, first.turn_id);
    assert.notEqual(sibling.artifact_id, first.artifact_id);
  }
  assert.equal(first.task_id, taskId);
  assert.match(first.task_id, /^task-[a-z0-9]+$/);
  assert.match(first.worker_session_id, /^worker-session-[a-z0-9]+$/);
  if (!await row.waitFor({ timeout: 10000 }).then(() => true, () => false)) {
    await page.reload({ waitUntil: 'domcontentloaded' });
    await row.waitFor();
  }
  await row.getByRole('button', {name: 'Open Worker ' + first.worker_session_id + ' for ' + taskTitle, exact: true}).click();
  await page.waitForURL(origin + '/workers/' + first.worker_session_id);
  await showExecution(first, /^Turn 1 Completed$/);
  let siblingReceipt;
  if (sibling) {
    siblingReceipt = await checkSibling(sibling);
    await mark('首轮同时冻结 A1 和 B1，A1 通过审核');
    await screenshot('01a-original-A1');
  }
  await selectTargetSeries(first);
  await workbench.getByRole('heading', { name: reportHeading }).waitFor();
  assert.equal(await version.inputValue(), first.artifact_id);
  await mark('首版冻结报告');
  await screenshot('01-first-report');
  const receipt = await clickReview(first);
  assert.equal(receipt.verdict, 'rework_required');
  assert.deepEqual(receipt.findings.map((item) => item.code), first.findings);
  assert.equal(receipt.findings.length, apiMigration ? 2 : 3);
  await page.getByText('Argus requested rework.', {exact:true}).waitFor();
  await page.getByText(receipt.findings.at(-1).summary, {exact:true}).scrollIntoViewIfNeeded();
  await mark(`Argus 首审指出${receipt.findings.length}项问题`, 3100);
  await screenshot('02-three-findings');

  const field = page.getByLabel('Request changes message');
  await requestForArtifact.click();
  await page.locator('.rework-target').getByText(first.artifact_id, { exact: true }).waitFor();
  assert.equal(await field.evaluate((field) => field === document.activeElement), true);
  await field.fill(reworkMarker + '\n按 Argus 发现修订研究报告\n' + receipt.findings.map(finding => finding.summary).join('\n'));
  await mark(namedReports ? '只对 B1 发起定向返工' : '从首版产物发起定向返工', 2300);
  await screenshot('02b-targeted-rework');
  const rework = commandResponse('rework', first);
  await page.getByRole('button', {name:'Request changes', exact:true}).click();
  await verifyReply(rework, 'rework', first);
  second = await gate('second');
  assert.equal(second.task_id, first.task_id);
  assert.equal(second.worker_session_id, first.worker_session_id);
  assert.ok(second.revision > first.revision);
  assert.notEqual(second.artifact_id, first.artifact_id);
  assert.notEqual(second.run_id, first.run_id);
  assert.notEqual(second.checksum, first.checksum);
  const actualReport = workbench.getByRole('heading', { name: reportHeading });
  await conversations.getByRole('button', { name: /^Turn 2 Completed$/ }).click();
  const currentRevision = page.getByText(`Task revision ${second.revision}`, { exact: true });
  if (!await currentRevision.waitFor({ timeout: 10000 }).then(() => true, () => false)) {
    await page.reload({ waitUntil: 'domcontentloaded' });
  }
  await currentRevision.waitFor();
  await showExecution(second, /^Turn 2 Completed$/);
  assert.equal(await page.getByLabel('Live Worker activity').count(), 0,
    'A completed, selected turn must not replay live output');
  const targetGroup = page.getByRole('group', { name: 'Rework target' });
  await targetGroup.getByRole('button', { name: first.artifact_id }).waitFor();
  await targetGroup.locator('summary').click();
  await targetGroup.getByText(first.run_id, { exact: true }).waitFor();
  await targetGroup.getByText(first.checksum.slice(7), { exact: true }).waitFor();
  await selectTargetSeries(first, second);
  await version.selectOption(first.artifact_id);
  await verifyProvenance(workbench, first.checksum);
  assert.equal(await requestForArtifact.count(), 0, 'Historical artifacts cannot be targeted on the current Task revision');
  await version.selectOption(second.artifact_id);
  await actualReport.scrollIntoViewIfNeeded();
  await mark('同一任务的第二版冻结报告', 2600);
  await screenshot('03-revised-report');
  const beforeAcceptComparison = await compareFrozenReports();
  await conversations.scrollIntoViewIfNeeded();
  await beforeAcceptComparison.comparison.locator('h3').first().scrollIntoViewIfNeeded();
  const focus = page.getByRole('button', { name: '专注阅读', exact: true });
  await focus.click();
  assert.equal(await focus.getAttribute('aria-pressed'), 'true');
  await mark('双栏对照两份冻结报告', 3300);
  await screenshot('03b-report-comparison');
  await page.keyboard.press('Escape');
  assert.equal(await focus.getAttribute('aria-pressed'), 'false');
  assert.equal(await workbench.getByLabel('Compare with').inputValue(), first.artifact_id);
  await workbench.getByLabel('Compare with').selectOption('');

  const checked = await clickReview(second);
  assert.equal(checked.verdict, 'passed');
  assert.deepEqual(checked.findings, []);
  await page.getByText('Argus review passed.', { exact: true }).waitFor();
  await mark('复审通过', 3000);
  await screenshot('04-review-passed');
  const accepted = commandResponse('accept', second);
  await page.getByRole('button', {name:'Accept', exact:true}).click();
  await verifyReply(accepted, 'accept', second);
  await mark('在页面点击 Accept', 1800);

  const taskPath = '/api/v1/views/task_summary/' + first.task_id;
  let detail;
  for (let n = 0; n < 60; n++) {
    const response = await context.request.get(origin + taskPath, {timeout: 3000});
    detail = (await response.json()).data;
    if (detail?.status === 'completed') break;
    await delay(250);
  }
  assert.equal(detail?.status, 'completed');
  assert.ok(detail.revision > second.revision);
  const listed = await reopenCompletedTask(row, first.task_id);
  await mark('浏览器刷新后仍是 completed', 2800);
  await screenshot('05-completed-after-refresh');

  const workerPath = '/api/v1/views/worker_detail/' + first.worker_session_id;
  const workerSnapshotReply = page.waitForResponse((response) =>
    response.url() === origin + workerPath && response.request().method() === 'GET');
  await row.getByRole('button', { name: 'Open Worker ' + first.worker_session_id + ' for ' + taskTitle, exact: true }).click();
  await page.waitForURL(origin + '/workers/' + first.worker_session_id);
  const workerReply = await workerSnapshotReply;
  assert.equal(workerReply.status(), 200);
  const workerSnapshot = await workerReply.json();
  assert.equal(workerSnapshot.view_type, 'worker_detail');
  assert.equal(workerSnapshot.view_id, first.worker_session_id);
  assert.equal(workerSnapshot.data.bound_task_id, first.task_id);
  assert.equal(workerSnapshot.data.task_status, 'completed');
  assert.equal(workerSnapshot.data.task_revision, detail.revision);
  assert.ok(workerSnapshot.available_actions.every(({ action }) => !['task.accept', 'task.rework'].includes(action)));
  if (listener.close_session) {
    closeReady = await gate('close-ready');
    assert.equal(closeReady.session,first.worker_session_id);
    const originalURL = page.url();
    await page.getByText('运行诊断',{exact:true}).click();
    await page.getByRole('button',{name:'关闭会话',exact:true}).click();
    await screenshot('close-confirmation');
    const closePath = '/api/v1/worker-sessions/'+closeReady.session+'/close';
    const isCloseReply = r => r.request().method()==='POST' && r.url()===origin+closePath;
    await page.evaluate(path => sessionStorage.setItem('switchback-test-drop-close-response',path),closePath);
    const initialReply = page.waitForResponse(isCloseReply);
    await page.getByRole('button',{name:'确认关闭',exact:true}).click();
    const initialResponse = await initialReply;
    assert.equal(initialResponse.status(),200);
    await page.getByText('关闭结果待确认。重试将使用原请求。',{exact:true}).waitFor();
    const firstCloseBody = await page.evaluate(() => {
      const key = 'switchback-test-first-close-response';
      const raw = sessionStorage.getItem(key);
      sessionStorage.removeItem(key);
      return raw;
    });
    assert.ok(firstCloseBody);
    const firstCloseResponse = Buffer.from(firstCloseBody);
    assert.equal(closeRequests.length,1);
    assert.ok(firstCloseResponse?.length);
    const firstClose = await gate('closed');
    assert.equal(firstClose.key,JSON.parse(closeRequests[0]).idempotency_key);
    assert.deepEqual(firstClose.receipt,JSON.parse(firstCloseResponse));
    await mark('关闭已生效，模拟浏览器未收到回执');
    await screenshot('close-response-lost');
    await page.reload({waitUntil:'domcontentloaded'});
    await page.getByText('运行诊断',{exact:true}).click();
    const retry = page.getByRole('button',{name:'重试关闭',exact:true});
    await retry.waitFor();
    await mark('刷新后从页面重试同一关闭请求');
    await screenshot('close-retry-after-refresh');
    const reply = page.waitForResponse(isCloseReply);
    await retry.click();
    const response = await reply;
    assert.equal(response.status(),200);
    const repeatedResponse = await response.body();
    assert.equal(closeRequests.length,2);
    assert.deepEqual(repeatedResponse,firstCloseResponse);
    const closeReceipt = JSON.parse(repeatedResponse);
    await writeFile(join(out,'close-first-response.json'),firstCloseResponse,{mode:0o600});
    await writeFile(join(out,'close-retry-response.json'),repeatedResponse,{mode:0o600});
    await signal('browser-close-retried');
    closeProof = await gate('close-retried');
    assert.equal(closeProof.key,firstClose.key);
    assert.deepEqual(closeProof.receipt,closeReceipt);
    closeProof.browser_retry = {
      request_count:closeRequests.length, replay_after_refresh:true,
      request_sha256:createHash('sha256').update(closeRequests[0]).digest('hex'),
      response_sha256:createHash('sha256').update(repeatedResponse).digest('hex'),
      same_request:true, same_response:true,
    };
    assert.equal(closeReceipt.worker_session_id,first.worker_session_id);
    assert.equal(closeReceipt.closed_revision,closeReady.revision+1);
    await page.goto(originalURL);
    await page.reload({waitUntil:'domcontentloaded'});
    const closedView = await context.request.get(origin+workerPath);
    const detailAfter = (await closedView.json()).data;
    assert.equal(detailAfter.status,'closed');
    assert.equal(detailAfter.task_status,'completed');
    assert.equal(detailAfter.session_revision,Number(closeProof.after[1]));
    await page.getByText('运行诊断',{exact:true}).click();
    await page.getByText('会话已关闭',{exact:true}).waitFor();
    assert.equal(await page.getByRole('button',{name:'关闭会话',exact:true}).count(),0);
    await screenshot('desktop-session-closed');
    await page.getByText('运行诊断',{exact:true}).click();
  }
  for (const turn of workerSnapshot.data.timeline_groups) {
    for (const field of ['started_at', 'terminal_at', 'latest_checkpointed_at']) {
      assert.match(turn[field], /Z$/, 'UTC clock on completed Worker turn: ' + field);
    }
  }
  await showExecution(first, /^Turn 1 Completed$/);
  await showExecution(second, /^Turn 2 Completed$/);
  if (sibling) {
    assert.deepEqual(await checkSibling(sibling), siblingReceipt);
    await screenshot('06a-desktop-original-A1');
  }
  await selectTargetSeries(first, second);
  await version.selectOption(second.artifact_id);
  await verifyProvenance(workbench, second.checksum);
  const reopenedComparison = await compareFrozenReports();
  await verifyArchivedReviews(receipt, checked);
  if (second.metric_table) {
    await reopenedComparison.comparison.getByRole('table', {name:'冻结数据表'}).first().scrollIntoViewIfNeeded();
    await screenshot('06b-desktop-frozen-tables');
  }
  assert.equal(reopenedComparison.baselineBody, beforeAcceptComparison.baselineBody);
  assert.equal(reopenedComparison.revisedBody, beforeAcceptComparison.revisedBody);
  assert.equal(await page.getByRole('button', { name: 'Accept', exact: true }).count(), 0);
  assert.equal(await page.getByRole('button', { name: 'Request changes', exact: true }).count(), 0);
  assert.equal(await requestForArtifact.count(), 0);
  assert.deepEqual(commands.map((item) => item.action), ['create', 'rework', 'accept']);
  assert.equal(blockedOtherPosts, 0);
  assert.equal(routeFailure, undefined);
  await conversations.scrollIntoViewIfNeeded();
  await mark('重新打开已验收任务，核对两轮与冻结报告', 2800);
  await screenshot('06-completed-worker-history');
  await context.close();
  await video.saveAs(join(out, 'Switchback-lets-quant-browser.webm'));

  // A fresh context cannot inherit desktop state. Only read the original Task.
  context = await recordingContext(390, 844);
  await context.route('**/*', route => {
    const request = route.request();
    if (new URL(request.url()).origin === origin && ['GET', 'HEAD'].includes(request.method())) {
      return route.continue();
    }
    blockedOtherPosts++;
    return route.abort();
  });
  page = await context.newPage();
  page.setDefaultTimeout(25000);
  const mobileVideo = page.video();
  ({ workbench, conversations, version, series, requestForArtifact, row } = controls(page));
  const mobileTask = await reopenCompletedTask(row, first.task_id);
  await mark('390 宽度重新打开并刷新已验收任务', 1400);
  await screenshot('07a-mobile-completed-after-refresh');
  await row.getByRole('button', { name: 'Open Worker ' + first.worker_session_id + ' for ' + taskTitle }).click();
  await page.waitForURL(origin + '/workers/' + first.worker_session_id);
  await page.reload({ waitUntil: 'domcontentloaded' });
  if (closeProof) {
    const worker = (await (await context.request.get(origin+workerPath)).json()).data;
    assert.equal(worker.status,'closed');
    assert.equal(worker.task_status,'completed');
    assert.equal(worker.session_revision,Number(closeProof.after[1]));
  }
  const navigation = page.getByRole('navigation', { name: 'Worker views' });
  await navigation.getByRole('button', { name: '对话与过程' }).click();
  await page.getByLabel('Worker timeline').waitFor();
  await mark('回看对话与执行过程', 1500);
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
  await navigation.getByRole('button', { name: '任务与轮次' }).click();
  await conversations.waitFor();
  await mark('回看轮次与产物记录', 1500);
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
  await navigation.getByRole('button', { name: '交付产物' }).click();
  if (sibling) {
    assert.deepEqual(await checkSibling(sibling), siblingReceipt);
    await mark('390 宽度刷新后，A1 与原回执仍可查看');
    await screenshot('07b-mobile-original-A1');
  }
  await selectTargetSeries(first, second);
  await version.selectOption(second.artifact_id);
  await workbench.getByLabel('Compare with').selectOption(first.artifact_id);
  await verifyArchivedReviews(receipt, checked);
  await workbench.getByRole('button', {name:'并排预览', exact:true}).click();
  const mobileComparison = await compareFrozenReports();
  assert.equal(mobileComparison.baselineBody, beforeAcceptComparison.baselineBody);
  assert.equal(mobileComparison.revisedBody, beforeAcceptComparison.revisedBody);
  if (second.metric_table) {
    const table = mobileComparison.comparison.getByRole('table', {name:'冻结数据表'}).last();
    await table.scrollIntoViewIfNeeded();
    await mark('原报告和修订版的冻结数据表', 1800);
    await screenshot('07c-mobile-frozen-tables');
  }
  await workbench.getByRole('button', {name:'行内差异', exact:true}).click();
  await mobileComparison.comparison.locator('.studio-compare-inline').waitFor();
  assert.equal(await page.getByRole('button', { name: 'Accept', exact: true }).count(), 0);
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
  await mobileComparison.comparison.locator('.studio-compare-inline').scrollIntoViewIfNeeded();
  await mark('回看两版差异和独立审核状态', 1800);
  await screenshot('07-mobile-reopened-archived-versions');
  assert.equal(blockedOtherPosts, 0);
  assert.equal(await requestForArtifact.count(), 0);
  assert.equal(await page.getByRole('button', { name: 'Request changes', exact: true }).count(), 0);
  await writeFile(join(out, 'browser-proof.json'), JSON.stringify({
    task_id: first.task_id, worker_session_id: first.worker_session_id, commands,
    refreshed_status: listed.status, refreshed_revision: detail.revision,
    first_artifact_id: first.artifact_id, second_artifact_id: second.artifact_id,
    reopened_viewports: [1440, 390], mobile_refreshed_status: mobileTask.status,
    session_close: closeProof, original_worker_url: origin + "/workers/" + first.worker_session_id,
    named_reports: namedReports, api_migration: apiMigration, a1_receipt: siblingReceipt ? compactReceipt(siblingReceipt) : null,
    metric_tables: [sibling, first, second].filter(item => item?.metric_table).map(item => ({
      artifact_id: item.artifact_id, checksum: item.checksum, rows: item.metric_table,
    })),
    historical_reviews: [receipt, checked].map(compactReceipt),
    first_findings: receipt.findings.length, second_findings: checked.findings.length,
    targeted_rework: true, compared_frozen_reports: true, execution_runs: [first.run_id, second.run_id],
    reopened_delivery: {
      status: workerSnapshot.data.task_status, revision: workerSnapshot.data.task_revision,
      decision_actions_hidden: true,
      frozen_reports: [first, second].map(({ artifact_id, checksum }) => ({ artifact_id, checksum })),
    }, marks
  }, null, 2) + '\n', {mode:0o600});
  await context.close();
  await mobileVideo.saveAs(join(out, 'Switchback-lets-quant-mobile.webm'));
  await signal('browser-completed');
} catch (error) {
  if (!page.isClosed()) await screenshot('error').catch(() => {});
  await context.close().catch(() => {});
  throw error;
} finally {
  await browser.close();
}
