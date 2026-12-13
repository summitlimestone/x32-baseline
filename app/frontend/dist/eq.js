// Draws X32 EQ curves (before vs after) as SVG.
// Uses the RBJ audio-EQ-cookbook biquads at 48 kHz, which is close to
// what the console does and plenty for "what did they change" at a glance.
(function () {
  const FS = 48000;
  const F_MIN = 20, F_MAX = 20000, DB = 15;

  function biquad(type, f0, gainDb, q) {
    const A = Math.pow(10, gainDb / 40);
    const w0 = 2 * Math.PI * Math.min(f0, FS * 0.49) / FS;
    const cs = Math.cos(w0), sn = Math.sin(w0);
    const alpha = sn / (2 * Math.max(q, 0.1));
    let b0, b1, b2, a0, a1, a2;
    switch (type) {
      case 'LShv': {
        const s = 2 * Math.sqrt(A) * alpha;
        b0 = A * ((A + 1) - (A - 1) * cs + s);
        b1 = 2 * A * ((A - 1) - (A + 1) * cs);
        b2 = A * ((A + 1) - (A - 1) * cs - s);
        a0 = (A + 1) + (A - 1) * cs + s;
        a1 = -2 * ((A - 1) + (A + 1) * cs);
        a2 = (A + 1) + (A - 1) * cs - s;
        break;
      }
      case 'HShv': {
        const s = 2 * Math.sqrt(A) * alpha;
        b0 = A * ((A + 1) + (A - 1) * cs + s);
        b1 = -2 * A * ((A - 1) + (A + 1) * cs);
        b2 = A * ((A + 1) + (A - 1) * cs - s);
        a0 = (A + 1) - (A - 1) * cs + s;
        a1 = 2 * ((A - 1) - (A + 1) * cs);
        a2 = (A + 1) - (A - 1) * cs - s;
        break;
      }
      case 'LCut':
        b0 = (1 + cs) / 2; b1 = -(1 + cs); b2 = (1 + cs) / 2;
        a0 = 1 + alpha; a1 = -2 * cs; a2 = 1 - alpha;
        break;
      case 'HCut':
        b0 = (1 - cs) / 2; b1 = 1 - cs; b2 = (1 - cs) / 2;
        a0 = 1 + alpha; a1 = -2 * cs; a2 = 1 - alpha;
        break;
      default: // PEQ, VEQ
        b0 = 1 + alpha * A; b1 = -2 * cs; b2 = 1 - alpha * A;
        a0 = 1 + alpha / A; a1 = -2 * cs; a2 = 1 - alpha / A;
    }
    return [b0 / a0, b1 / a0, b2 / a0, a1 / a0, a2 / a0];
  }

  function magDb(c, f) {
    const w = 2 * Math.PI * f / FS;
    const c1 = Math.cos(w), s1 = Math.sin(w), c2 = Math.cos(2 * w), s2 = Math.sin(2 * w);
    const nr = c[0] + c[1] * c1 + c[2] * c2, ni = -(c[1] * s1 + c[2] * s2);
    const dr = 1 + c[3] * c1 + c[4] * c2, di = -(c[3] * s1 + c[4] * s2);
    return 10 * Math.log10((nr * nr + ni * ni) / (dr * dr + di * di));
  }

  function response(state, f) {
    if (!state) return null;
    let db = 0;
    if (state.on) {
      for (const b of state.bands) {
        if ((b.type === 'PEQ' || b.type === 'VEQ' || b.type.endsWith('Shv')) && b.gain === 0) continue;
        db += magDb(biquad(b.type, b.freq, b.gain, b.q), f);
      }
    }
    if (state.hasLowCut && state.lowCut) {
      const n = Math.max(1, (state.lowCutSlope || 12) / 6);
      db += -10 * Math.log10(1 + Math.pow(state.lowCutHz / f, 2 * n));
    }
    return db;
  }

  function path(state, w, h) {
    if (!state) return '';
    const pts = [];
    for (let i = 0; i <= 200; i++) {
      const f = F_MIN * Math.pow(F_MAX / F_MIN, i / 200);
      const db = Math.max(-DB - 3, Math.min(DB + 3, response(state, f)));
      pts.push(`${(i / 200 * w).toFixed(1)},${(h / 2 - db / DB * h / 2).toFixed(1)}`);
    }
    return 'M' + pts.join('L');
  }

  function x(f, w) { return Math.log(f / F_MIN) / Math.log(F_MAX / F_MIN) * w; }

  // Returns an SVG string comparing before and after.
  window.eqGraph = function (before, after, color) {
    const w = 420, h = 150;
    const grid = [];
    for (const f of [50, 100, 200, 500, 1000, 2000, 5000, 10000]) {
      const gx = x(f, w).toFixed(1);
      grid.push(`<line x1="${gx}" y1="0" x2="${gx}" y2="${h}" class="eq-grid"/>`);
      grid.push(`<text x="${+gx + 3}" y="${h - 4}" class="eq-label">${f >= 1000 ? f / 1000 + 'k' : f}</text>`);
    }
    for (const d of [-12, -6, 6, 12]) {
      const gy = (h / 2 - d / DB * h / 2).toFixed(1);
      grid.push(`<line x1="0" y1="${gy}" x2="${w}" y2="${gy}" class="eq-grid"/>`);
      grid.push(`<text x="3" y="${+gy - 3}" class="eq-label">${d > 0 ? '+' : ''}${d}</text>`);
    }
    const off = (s) => s && !s.on ? ' (EQ off)' : '';
    return `
      <figure class="eq">
        <svg viewBox="0 0 ${w} ${h}" preserveAspectRatio="none" role="img" aria-label="EQ curve before and after">
          ${grid.join('')}
          <line x1="0" y1="${h / 2}" x2="${w}" y2="${h / 2}" class="eq-zero"/>
          <path d="${path(before, w, h)}" class="eq-before"/>
          <path d="${path(after, w, h)}" class="eq-after" style="stroke:${color}"/>
        </svg>
        <figcaption>
          <span class="key key-before"></span>Before${off(before)}
          <span class="key key-after" style="background:${color}"></span>After${off(after)}
        </figcaption>
      </figure>`;
  };
})();
