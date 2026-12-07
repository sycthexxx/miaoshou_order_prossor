const options = {
  origin: 'https://erp.91miaoshou.com',
  delayMs: 4000,
  pauseStart: 60,
  pauseEnd: 9 * 60
};

export async function attachNoticeDismissal(context) {
  await context.addInitScript(installNoticeDismissal, options);
  await Promise.all(context.pages().map(page =>
    page.evaluate(installNoticeDismissal, options).catch(() => {
      // A concurrent navigation receives the init script in the new document.
    })
  ));
}

export function installNoticeDismissal({origin, delayMs, pauseStart, pauseEnd}) {
  if (window.top !== window || location.origin !== origin || window.__orderNoticeDismissal) return;
  window.__orderNoticeDismissal = true;

  const beijing = new Intl.DateTimeFormat('en-GB', {
    timeZone: 'Asia/Shanghai', hour: '2-digit', minute: '2-digit', hourCycle: 'h23'
  });
  const titlePattern = /^(?:妙手公告|系统公告|公告通知|更新公告|版本更新|功能更新|升级公告|系统通知|新功能上线)$/;
  const closePattern = /^(?:关闭|close|close this dialog|×)$/i;
  const dialogSelector = 'dialog[open], [role="dialog"], [role="alertdialog"], .jx-dialog, .el-dialog, .ant-modal';
  const titleSelector = '.jx-dialog__title, .el-dialog__title, .ant-modal-title, h1, h2, h3';
  const headerButton = '.jx-dialog__headerbtn, .el-dialog__headerbtn, .ant-modal-close';
  const normalize = value => (value || '').trim();
  let seen = new Map();

  function visible(element) {
    return element.getClientRects().length > 0 && getComputedStyle(element).visibility === 'visible';
  }

  function dismissNotices() {
    const [hour, minute] = beijing.format(new Date()).split(':').map(Number);
    const time = hour * 60 + minute;
    const paused = pauseStart <= pauseEnd
      ? time >= pauseStart && time < pauseEnd
      : time >= pauseStart || time < pauseEnd;
    if (paused) {
      seen.clear();
      return;
    }

    const next = new Map();
    const now = Date.now();
    for (const dialog of document.querySelectorAll(dialogSelector)) {
      if (!visible(dialog)) continue;
      const titleId = dialog.getAttribute('aria-labelledby');
      const title = normalize((titleId && document.getElementById(titleId)?.textContent)
        || dialog.getAttribute('aria-label') || dialog.querySelector(titleSelector)?.textContent);
      if (!titlePattern.test(title)) continue;
      const buttons = [...dialog.querySelectorAll('button, [role="button"]')];
      if ([...dialog.querySelectorAll('input:not([type="hidden"]), select, textarea, [contenteditable="true"]')].some(visible)
        || buttons.some(button => visible(button) && /同意|授权|验证码|确认|提交|支付|删除/.test(button.textContent || ''))) continue;

      const close = buttons.find(button => visible(button) && !button.matches(':disabled, [aria-disabled="true"]')
        && (button.matches(headerButton) || closePattern.test(normalize(button.getAttribute('aria-label')
          || button.getAttribute('title') || button.textContent))));
      if (!close) continue;

      const previous = seen.get(dialog);
      const since = previous?.close === close && previous.title === title ? previous.since : now;
      next.set(dialog, {close, since, title});
      if (now - since < delayMs) continue;
      const rect = close.getBoundingClientRect();
      if (close.contains(document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2))) {
        close.click();
        break;
      }
    }
    seen = next;
  }

  setInterval(dismissNotices, 500);
}
