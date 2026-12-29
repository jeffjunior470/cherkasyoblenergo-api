// The page is readable without this script: it adds the current-time line and the selected queue card.
(() => {
  const mine = document.getElementById('mine');
  const KEY = 'my-queue';
  const store = {
    get() { try { return localStorage.getItem(KEY); } catch { return null; } },
    set(v) { try { v ? localStorage.setItem(KEY, v) : localStorage.removeItem(KEY); } catch {} },
  };
  // Current time in Kyiv, whatever the device time zone is.
  const kyivNow = () => {
    const s = new Date().toLocaleString('sv-SE', { timeZone: 'Europe/Kyiv' });
    const [date, time] = s.split(' ');
    const [h, m] = time.split(':').map(Number);
    return { date, min: h * 60 + m };
  };
  const hm = (m) => String(Math.floor(m / 60)).padStart(2, '0') + ':' + String(m % 60).padStart(2, '0');
  const dur = (m) => [m >= 60 && Math.floor(m / 60) + ' год', m % 60 && (m % 60) + ' хв'].filter(Boolean).join(' ');
  const ICON = {
    on: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 18h6M10 21h4M8.5 14.5a6 6 0 1 1 7 0c-.7.6-1 1.2-1 2h-5c0-.8-.3-1.4-1-2z"/></svg>',
    off: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 18h6M10 21h4M7.2 7.2a6 6 0 0 0 1.3 7.3c.7.6 1 1.2 1 2h5M10 4a6 6 0 0 1 7.3 7.9M4 4l16 16"/></svg>',
  };
  let selected = store.get();
  const chips = [...document.querySelectorAll('.chips button')];
  if (chips.length === 1) selected = chips[0].dataset.q;

  function render() {
    const now = kyivNow();
    document.querySelectorAll('.chart').forEach((c) => {
      const today = c.dataset.date === now.date;
      c.classList.toggle('has-now', today);
      if (today) {
        c.style.setProperty('--now', now.min / 60);
        c.querySelector('.now-tag').textContent = hm(now.min);
        c.querySelectorAll('.bar').forEach((b) => {
          const s = b.style.getPropertyValue('--s') * 60, e = b.style.getPropertyValue('--e') * 60;
          const cut = s < now.min && now.min < e;
          b.classList.toggle('cut-l', cut && now.min - s >= e - now.min);
          b.classList.toggle('cut-r', cut && now.min - s < e - now.min);
        });
      }
    });
    chips.forEach((b) => b.setAttribute('aria-pressed', b.dataset.q === selected));
    document.querySelectorAll('.rows li').forEach((r) => r.classList.toggle('is-mine', r.dataset.q === selected));
    document.querySelectorAll('.mine-key').forEach((k) => { k.hidden = !k.closest('.legend').nextElementSibling.querySelector('.is-mine .bar'); });
    if (!mine) return;
    mine.hidden = false;
    const state = mine.querySelector('.state'), next = mine.querySelector('.state-next'), day = mine.querySelector('.state-day');
    const chart = document.querySelector('.chart');
    const row = chart.querySelector(`li[data-q="${selected}"]`);
    state.className = 'state'; next.textContent = ''; day.textContent = '';
    if (!row) { state.textContent = 'Оберіть свою чергу'; next.textContent = 'Сторінка запам’ятає її та покаже, коли чекати відключення.'; return; }
    const label = 'Черга ' + selected.replace('_', '.');
    if (row.dataset.raw) { state.textContent = label; next.textContent = row.querySelector('.raw').textContent; return; }
    // Merge adjacent slots so that no power is promised between two joined outages
    const slots = [];
    JSON.parse(row.dataset.slots).forEach(([s, e]) => {
      const last = slots[slots.length - 1];
      last && last[1] >= s ? (last[1] = Math.max(last[1], e)) : slots.push([s, e]);
    });
    const total = slots.reduce((a, [s, e]) => a + e - s, 0);
    const list = slots.map(([s, e]) => hm(s) + '–' + hm(e)).join(', ');
    const from = Number(chart.dataset.from);
    const scope = from ? `В оновленні з ${hm(from)}` : 'За добу';
    if (chart.dataset.date !== now.date || now.min < from) {
      state.textContent = total ? `${label}: ${dur(total)} без світла` : `${label}: відключень не вказано`;
      next.textContent = list;
      day.textContent = from ? `Оновлення описує лише час із ${hm(from)}.` : '';
      return;
    }
    const cur = slots.find(([s, e]) => s <= now.min && now.min < e);
    const nxt = slots.find(([s]) => s > now.min);
    state.classList.add(cur ? 'off' : 'on');
    state.innerHTML = ICON[cur ? 'off' : 'on'] + `<span>${cur ? 'За графіком світла немає' : 'За графіком світло є'}</span>`;
    next.textContent = cur
      ? (cur[1] === 1440 ? 'Відключення триває до кінця доби.' : `Мають увімкнути о ${hm(cur[1])}, через ${dur(cur[1] - now.min)}.`)
      : (nxt ? `Мають вимкнути о ${hm(nxt[0])}, через ${dur(nxt[0] - now.min)}.` : 'До кінця доби відключень більше немає в графіку.');
    day.textContent = total ? `${scope} черга ${selected.replace('_', '.')} без світла ${dur(total)}: ${list}` : `${scope} відключень для черги ${selected.replace('_', '.')} не вказано.`;
  }
  chips.forEach((b) => b.addEventListener('click', () => {
    selected = selected === b.dataset.q && chips.length > 1 ? null : b.dataset.q;
    store.set(selected);
    render();
  }));
  render();
  setInterval(render, 30000);
})();
