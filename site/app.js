(() => {
  const $ = (s, el = document) => el.querySelector(s);
  const $$ = (s, el = document) => [...el.querySelectorAll(s)];
  const still = matchMedia('(prefers-reduced-motion: reduce)').matches;

  // Copy buttons.
  $$('[data-copy], .code .copy').forEach(btn => btn.addEventListener('click', async () => {
    const box = btn.closest('.code');
    const text = btn.dataset.copy || $$('pre', box).find(p => !p.hidden).textContent;
    try { await navigator.clipboard.writeText(text); btn.textContent = 'copied'; }
    catch { btn.textContent = 'select and copy'; }
    setTimeout(() => (btn.textContent = 'copy'), 1500);
  }));

  // Code tabs.
  $$('.code').forEach(box => {
    const tabs = $$('[role=tab]', box), panes = $$('pre', box);
    tabs.forEach((tab, i) => tab.addEventListener('click', () => {
      tabs.forEach((t, j) => t.setAttribute('aria-selected', i === j));
      panes.forEach((p, j) => (p.hidden = i !== j));
    }));
  });

  // Reveal on scroll.
  const io = new IntersectionObserver(es => es.forEach(e => {
    if (e.isIntersecting) { e.target.classList.add('in'); io.unobserve(e.target); }
  }), { rootMargin: '0px 0px -40px' });
  $$('.reveal').forEach(el => io.observe(el));

  // Guide: mark the section being read, and fold the contents on small screens.
  const toc = $('.toc');
  if (toc) {
    if (matchMedia('(max-width: 900px)').matches) toc.open = false;
    const links = $$('a', toc);
    const mark = () => {
      let current = links[0];
      for (const a of links) if ($(a.hash).getBoundingClientRect().top < 140) current = a;
      links.forEach(a => a.classList.toggle('on', a === current));
    };
    addEventListener('scroll', mark, { passive: true });
    mark();
  }

  // Home: replay of real searches, captured from zenith-search 0.2.2 with default settings.
  const out = $('#out');
  if (!out) return;
  const runs = [
    ['money back', 'can I get my money back?', [['refunds.md', 0.84, 'Refunds are accepted within 30 days of delivery.']]],
    ['typos', 'kubernetse clustr upgrade', [['clusters.md', 1, 'Kubernetes clusters are upgraded one node pool at a time.']]],
    ['sounds like', 'Smyth invoice', [['clients.md', 0.98, 'The Smith account is billed quarterly; send the invoice to their finance team.'], ['refunds.md', 0.45, 'Refunds are accepted within 30 days of delivery.']]],
    ['meaning', 'how do I look after my vehicle', [['garage.md', 0.93, 'Change the engine oil every 10,000 km and check tyre pressure monthly.']]],
    ['not there', 'what goes on a pizza', []],
  ];
  const ask = $('#q'), reels = $('.reels'), chips = $$('.chips button');
  let turn = 0, timers = [], auto = !still;
  const later = (fn, ms) => timers.push(setTimeout(fn, ms));
  const el = (tag, cls, text) => { const n = document.createElement(tag); if (cls) n.className = cls; if (text) n.textContent = text; return n; };

  function results(hits) {
    reels.classList.remove('busy');
    if (!hits.length) {
      const card = el('div', 'hit none');
      card.append(el('b', '', 'NO PASSAGES'), el('div', '', 'Nothing here answers that, so nothing comes back.'));
      out.replaceChildren(card);
      return;
    }
    out.replaceChildren(...hits.map(([file, rel, text], i) => {
      const card = el('div', 'hit'), head = el('b'), meter = el('div', 'meter'), bar = el('i');
      card.style.animationDelay = i * 0.12 + 's';
      head.append(el('span', '', `[${i + 1}] ${file}`), el('span', '', `relevance ${rel.toFixed(2)}`));
      bar.style.width = rel * 100 + '%';
      meter.append(bar);
      card.append(head, meter, el('div', '', text));
      return card;
    }));
  }

  function run(i) {
    timers.forEach(clearTimeout);
    timers = [];
    turn = i;
    const [, q, hits] = runs[i];
    chips.forEach((c, j) => c.setAttribute('aria-pressed', i === j));
    out.replaceChildren();
    if (still) { ask.textContent = q; results(hits); return; }
    reels.classList.add('busy');
    ask.textContent = '';
    const caret = el('i');
    const typed = document.createTextNode('');
    ask.append(typed, caret);
    [...q].forEach((ch, n) => later(() => (typed.data += ch), 35 * n));
    later(() => results(hits), 35 * q.length + 250);
    if (auto) later(() => run((turn + 1) % runs.length), 35 * q.length + 4200);
  }
  chips.forEach((c, i) => c.addEventListener('click', () => { auto = false; run(i); }));
  run(0);
})();
