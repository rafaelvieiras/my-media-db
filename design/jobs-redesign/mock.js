/* MyMediaDB — Jobs redesign mockups
   Shared data, icons, rendering and interactions for variant A (Control room)
   and variant B (Operations board). No external dependencies. */
(function () {
  'use strict';

  /* ---------------------------------------------------------------------- */
  /* Icons (lucide-style, inline so file:// needs no network)               */
  /* ---------------------------------------------------------------------- */

  var ICONS = {
    library:
      '<path d="m16 6 4 14"/><path d="M12 6v14"/><path d="M8 8v12"/><path d="M4 4v16"/>',
    listChecks:
      '<path d="m3 17 2 2 4-4"/><path d="m3 7 2 2 4-4"/><path d="M13 6h8"/><path d="M13 12h8"/><path d="M13 18h8"/>',
    trash:
      '<path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/><line x1="10" x2="10" y1="11" y2="17"/><line x1="14" x2="14" y1="11" y2="17"/>',
    briefcase:
      '<path d="M16 20V4a2 2 0 0 0-2-2h-4a2 2 0 0 0-2 2v16"/><rect width="20" height="14" x="2" y="6" rx="2"/>',
    listOrdered:
      '<path d="M10 6h11"/><path d="M10 12h11"/><path d="M10 18h11"/><path d="M4 6h1v4"/><path d="M4 10h2"/><path d="M6 18H4c0-1 2-2 2-3s-1-1.5-2-1"/>',
    settings:
      '<path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z"/><circle cx="12" cy="12" r="3"/>',
    plug:
      '<path d="M12 22v-5"/><path d="M9 8V2"/><path d="M15 8V2"/><path d="M18 8v5a4 4 0 0 1-4 4h-4a4 4 0 0 1-4-4V8Z"/>',
    webhook:
      '<path d="M18 16.98h-5.99c-1.1 0-1.95.94-2.48 1.9A4 4 0 0 1 2 17c.01-.7.2-1.4.57-2"/><path d="m6 17 3.13-5.78c.53-.97.1-2.18-.5-3.1a4 4 0 1 1 6.89-4.06"/><path d="m12 6 3.13 5.73C15.66 12.7 16.9 13 18 13a4 4 0 0 1 0 8"/>',
    fileQuestion:
      '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3"/><path d="M12 17h.01"/>',
    activity: '<path d="M22 12h-4l-3 9L9 3l-3 9H2"/>',
    search: '<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>',
    chevronDown: '<path d="m6 9 6 6 6-6"/>',
    chevronRight: '<path d="m9 18 6-6-6-6"/>',
    menu:
      '<line x1="4" x2="20" y1="12" y2="12"/><line x1="4" x2="20" y1="6" y2="6"/><line x1="4" x2="20" y1="18" y2="18"/>',
    x: '<path d="M18 6 6 18"/><path d="m6 6 12 12"/>',
    play: '<polygon points="6 3 20 12 6 21 6 3"/>',
    loader: '<path d="M21 12a9 9 0 1 1-6.219-8.56"/>',
    clock: '<circle cx="12" cy="12" r="10"/><polyline points="12 6 12 12 16 14"/>',
    history:
      '<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/><path d="M12 7v5l4 2"/>',
    circleCheck: '<circle cx="12" cy="12" r="10"/><path d="m9 12 2 2 4-4"/>',
    circleX: '<circle cx="12" cy="12" r="10"/><path d="m15 9-6 6"/><path d="m9 9 6 6"/>',
    triangleAlert:
      '<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/><path d="M12 9v4"/><path d="M12 17h.01"/>',
    calendarClock:
      '<path d="M21 7.5V6a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h3.5"/><path d="M16 2v4"/><path d="M8 2v4"/><path d="M3 10h5"/><path d="M17.5 17.5 16 16.3V14"/><circle cx="16" cy="16" r="6"/>',
    sliders:
      '<line x1="4" x2="4" y1="21" y2="14"/><line x1="4" x2="4" y1="10" y2="3"/><line x1="12" x2="12" y1="21" y2="12"/><line x1="12" x2="12" y1="8" y2="3"/><line x1="20" x2="20" y1="21" y2="16"/><line x1="20" x2="20" y1="12" y2="3"/><line x1="2" x2="6" y1="14" y2="14"/><line x1="10" x2="14" y1="8" y2="8"/><line x1="18" x2="22" y1="16" y2="16"/>',
    refresh:
      '<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/>',
    arrowLeft: '<path d="m12 19-7-7 7-7"/><path d="M19 12H5"/>',
    arrowRight: '<path d="M5 12h14"/><path d="m12 5 7 7-7 7"/>',
    languages:
      '<path d="m5 8 6 6"/><path d="m4 14 6-6 2-3"/><path d="M2 5h12"/><path d="M7 2h1"/><path d="m22 22-5-10-5 10"/><path d="M14 18h6"/>',
    timer:
      '<line x1="10" x2="14" y1="2" y2="2"/><line x1="12" x2="15" y1="14" y2="11"/><circle cx="12" cy="14" r="8"/>',
    check: '<path d="M20 6 9 17l-5-5"/>',
    panelRight:
      '<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M15 3v18"/>',
    info: '<circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/>',
  };

  function icon(name, size, extraClass) {
    var inner = ICONS[name] || '';
    var s = size || 16;
    return (
      '<svg class="icon' +
      (extraClass ? ' ' + extraClass : '') +
      '" width="' +
      s +
      '" height="' +
      s +
      '" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">' +
      inner +
      '</svg>'
    );
  }

  function esc(value) {
    return String(value == null ? '' : value)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  /* ---------------------------------------------------------------------- */
  /* Time and number helpers (fixed "now" keeps the mock deterministic)     */
  /* ---------------------------------------------------------------------- */

  var NOW = new Date('2026-12-30T09:42:00');
  var MONTHS = [
    'Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun',
    'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec',
  ];
  var DAYS = [
    'Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday',
  ];
  var numberFormatter = new Intl.NumberFormat('en-US');

  function fmtNum(n) {
    return numberFormatter.format(Number(n) || 0);
  }

  function fmtDuration(ms) {
    if (ms == null || !isFinite(ms)) return null;
    var total = Math.max(0, Math.round(ms / 1000));
    var h = Math.floor(total / 3600);
    var m = Math.floor((total % 3600) / 60);
    var s = total % 60;
    if (h > 0) return h + 'h ' + String(m).padStart(2, '0') + 'm';
    if (m > 0) return m + 'm ' + String(s).padStart(2, '0') + 's';
    return s + 's';
  }

  function startOfDay(d) {
    var x = new Date(d.getTime());
    x.setHours(0, 0, 0, 0);
    return x;
  }

  function hhmm(d) {
    return (
      String(d.getHours()).padStart(2, '0') +
      ':' +
      String(d.getMinutes()).padStart(2, '0')
    );
  }

  function formatStamp(value) {
    var d = value instanceof Date ? value : new Date(value);
    if (isNaN(d.getTime())) return '—';
    var diffDays = Math.round(
      (startOfDay(d).getTime() - startOfDay(NOW).getTime()) / 86400000,
    );
    var time = hhmm(d);
    // Relative labels are only safe inside the reference year: a next run that
    // crosses New Year must show the year so "Jan 1" is unambiguous.
    if (d.getFullYear() === NOW.getFullYear()) {
      if (diffDays === 0) return 'Today, ' + time;
      if (diffDays === -1) return 'Yesterday, ' + time;
      if (diffDays === 1) return 'Tomorrow, ' + time;
    }
    var year = d.getFullYear() !== NOW.getFullYear() ? ', ' + d.getFullYear() : '';
    return MONTHS[d.getMonth()] + ' ' + d.getDate() + year + ', ' + time;
  }

  function relativeFuture(d) {
    var diff = d.getTime() - NOW.getTime();
    if (diff <= 0) return 'now';
    var mins = Math.round(diff / 60000);
    if (mins < 60) return 'in ' + Math.max(1, mins) + 'm';
    var hours = Math.round(diff / 3600000);
    if (hours < 24) return 'in ' + hours + 'h';
    return 'in ' + Math.round(diff / 86400000) + 'd';
  }

  /* Cron: a small 5-field parser for the mock (minute hour day month weekday).
     It accepts numbers, JAN-DEC / SUN-SAT names, lists, ranges and /steps like
     the backend's robfig/cron standard parser, and rejects @descriptors and the
     L/W/# extensions. The index documents that limitation explicitly. */
  var MONTH_NAMES = {
    jan: 1, feb: 2, mar: 3, apr: 4, may: 5, jun: 6,
    jul: 7, aug: 8, sep: 9, oct: 10, nov: 11, dec: 12,
  };
  var DOW_NAMES = {
    sun: 0, mon: 1, tue: 2, wed: 3, thu: 4, fri: 5, sat: 6,
  };
  var CRON_FIELDS = [
    { key: 'minute', label: 'Minute', min: 0, max: 59 },
    { key: 'hour', label: 'Hour', min: 0, max: 23 },
    { key: 'dom', label: 'Day of month', min: 1, max: 31, allowQuestion: true },
    { key: 'month', label: 'Month', min: 1, max: 12, names: MONTH_NAMES },
    { key: 'dow', label: 'Weekday', min: 0, max: 6, names: DOW_NAMES, allowQuestion: true },
  ];

  function parseCronAtom(token, field) {
    var raw = String(token).trim();
    if (!raw) return null;
    var value;
    if (/^\d+$/.test(raw)) {
      value = Number(raw);
    } else if (field.names && field.names[raw.toLowerCase()] !== undefined) {
      value = field.names[raw.toLowerCase()];
    } else {
      return null;
    }
    if (!Number.isInteger(value) || value < field.min || value > field.max) {
      return null;
    }
    return value;
  }

  function parseCronField(raw, field) {
    var trimmed = String(raw).trim();
    if (!trimmed) return { ok: false };
    var wildcardToken = trimmed === '*' || (trimmed === '?' && field.allowQuestion);
    var seen = {};
    var parts = trimmed.split(',');
    if (wildcardToken) {
      for (var w = field.min; w <= field.max; w += 1) seen[w] = true;
    } else {
      for (var i = 0; i < parts.length; i += 1) {
        var part = parts[i];
        if (!part) return { ok: false };
        var slash = part.split('/');
        if (slash.length > 2) return { ok: false };
        var base = slash[0];
        var step = 1;
        if (slash.length === 2) {
          if (!/^\d+$/.test(slash[1])) return { ok: false };
          step = Number(slash[1]);
          if (step < 1) return { ok: false };
        }
        var start;
        var end;
        if (base === '*' || (base === '?' && field.allowQuestion)) {
          start = field.min;
          end = field.max;
        } else if (base.indexOf('-') !== -1) {
          var range = base.split('-');
          if (range.length !== 2) return { ok: false };
          start = parseCronAtom(range[0], field);
          end = parseCronAtom(range[1], field);
          if (start === null || end === null || start > end) return { ok: false };
        } else {
          start = parseCronAtom(base, field);
          if (start === null) return { ok: false };
          end = slash.length === 2 ? field.max : start;
        }
        for (var value = start; value <= end; value += step) seen[value] = true;
      }
    }
    var values = Object.keys(seen)
      .map(Number)
      .sort(function (a, b) {
        return a - b;
      });
    if (!values.length) return { ok: false };
    return { ok: true, any: wildcardToken, values: values };
  }

  function parseCronDetailed(cron) {
    var trimmed = String(cron == null ? '' : cron).trim();
    if (!trimmed) return { valid: false, message: 'Schedule is empty.' };
    if (trimmed.charAt(0) === '@') {
      return {
        valid: false,
        message:
          'Use 5 fields; @descriptors are not supported in this mock preview.',
      };
    }
    var parts = trimmed.split(/\s+/);
    if (parts.length !== 5) {
      return {
        valid: false,
        message: 'Schedule must have 5 fields: minute hour day month weekday.',
      };
    }
    var spec = { raw: trimmed };
    for (var i = 0; i < CRON_FIELDS.length; i += 1) {
      var field = CRON_FIELDS[i];
      var parsed = parseCronField(parts[i], field);
      if (!parsed.ok) {
        var range = field.min + '–' + field.max;
        return {
          valid: false,
          message:
            field.label + ' must be ' + range + ' (numbers, names, lists, ranges, * or /step).',
        };
      }
      spec[field.key] = parsed;
    }
    return { valid: true, spec: spec };
  }

  function parseCron(cron) {
    if (!cron) return null;
    var result = parseCronDetailed(cron);
    return result.valid ? result.spec : null;
  }

  function describeCron(cron) {
    if (!cron) return 'Manual only';
    var parsed = parseCron(cron);
    if (!parsed) return String(cron);
    var minute = parsed.minute.values.length === 1 ? parsed.minute.values[0] : null;
    var hour = parsed.hour.values.length === 1 ? parsed.hour.values[0] : null;
    var time =
      hour == null || minute == null
        ? null
        : String(hour).padStart(2, '0') + ':' + String(minute).padStart(2, '0');
    if (
      parsed.hour.any &&
      minute != null &&
      parsed.dom.any &&
      parsed.month.any &&
      parsed.dow.any
    ) {
      return 'Hourly at minute ' + minute;
    }
    if (time) {
      if (parsed.dom.any && parsed.month.any && parsed.dow.any) {
        return 'Daily at ' + time;
      }
      if (
        parsed.dom.any &&
        parsed.month.any &&
        parsed.dow.values.join(',') === '1,2,3,4,5'
      ) {
        return 'Weekdays at ' + time;
      }
      if (parsed.dom.any && parsed.month.any && parsed.dow.values.length === 1) {
        return 'Weekly on ' + DAYS[parsed.dow.values[0]] + ' at ' + time;
      }
      if (parsed.month.any && parsed.dow.any && parsed.dom.values.length === 1) {
        return 'Monthly on day ' + parsed.dom.values[0] + ' at ' + time;
      }
    }
    return 'Custom (' + parsed.raw + ')';
  }

  function cronFieldHas(field, value) {
    return field.any || field.values.indexOf(value) !== -1;
  }

  function nextRunDate(cron) {
    var parsed = parseCron(cron);
    if (!parsed) return null;
    var start = new Date(NOW.getTime());
    start.setSeconds(0, 0);
    start.setMilliseconds(0);
    start.setMinutes(start.getMinutes() + 1);
    var firstDay = startOfDay(start);
    for (var offset = 0; offset < 3660; offset += 1) {
      var day = new Date(firstDay.getTime());
      day.setDate(firstDay.getDate() + offset);
      if (!cronFieldHas(parsed.month, day.getMonth() + 1)) continue;
      var domMatch = cronFieldHas(parsed.dom, day.getDate());
      var dowMatch = cronFieldHas(parsed.dow, day.getDay());
      var dayMatch;
      if (parsed.dom.any && parsed.dow.any) dayMatch = true;
      else if (parsed.dom.any) dayMatch = dowMatch;
      else if (parsed.dow.any) dayMatch = domMatch;
      else dayMatch = domMatch || dowMatch;
      if (!dayMatch) continue;
      for (var h = 0; h < parsed.hour.values.length; h += 1) {
        for (var m = 0; m < parsed.minute.values.length; m += 1) {
          var candidate = new Date(
            day.getFullYear(),
            day.getMonth(),
            day.getDate(),
            parsed.hour.values[h],
            parsed.minute.values[m],
            0,
            0,
          );
          if (candidate.getTime() >= start.getTime()) return candidate;
        }
      }
    }
    return null;
  }

  function scheduleSummary(job) {
    if (!job.cron) return job.enabled ? 'Enabled · no cron' : 'Manual only';
    var desc = describeCron(job.cron);
    if (!job.enabled) return 'Paused · ' + desc;
    return desc;
  }

  function nextRunDisplay(job) {
    if (!job.cron) return job.enabled ? 'No next run' : 'Manual only';
    if (!job.enabled) return 'Paused';
    var d = nextRunDate(job.cron);
    return d ? formatStamp(d) : 'After next match';
  }

  function countsText(ok, failed) {
    var parts = [];
    if (ok > 0) parts.push(fmtNum(ok) + ' ok');
    if (failed > 0) parts.push(fmtNum(failed) + ' failed');
    return parts.length ? parts.join(' · ') : null;
  }

  /* ---------------------------------------------------------------------- */
  /* Mock dataset — jobs after the upcoming changes                          */
  /* ---------------------------------------------------------------------- */

  var CATEGORIES = {
    scans: { label: 'Library scans', short: 'Scans' },
    enrichment: { label: 'Enrichment & artwork', short: 'Enrichment' },
    maintenance: { label: 'Maintenance', short: 'Maintenance' },
  };
  var CATEGORY_ORDER = ['scans', 'enrichment', 'maintenance'];

  var ARTWORK_LOCK_ERROR =
    'Artwork sweep aborted before checking any entity: listing the due artwork set failed with database is locked (SQLITE_BUSY) after 5 retries while another writer held the catalog. No entity was marked; the previous successful sweep on 2026-12-29 is intact. Run again after the lock clears, or wait for tomorrow\'s scheduled attempt at 04:30.';

  // Single worker (execution concurrency = 1), so the seeded timeline below is
  // deliberately chronological:
  //   03:00 backup_vacuum (disabled, never ran)
  //   04:00 saude_biblioteca (enabled, 21m34s -> ends 04:21:34)
  //   04:30 artwork_sweep (enabled, failed in 1m12s -> ends 04:31:12)
  //   05:00 midias_faltantes (enabled, 12m04s -> ends 05:12:04)
  // trailer_tema_faltantes (disabled, last enabled Dec 23-26) and
  // sugerir_identidades (disabled, last enabled Dec 23-26) both kept their
  // seeded daily crons and ran daily while enabled.
  var JOBS = [
    {
      id: 'saude_biblioteca',
      name: 'Library health (scan + curation)',
      shortName: 'Library health',
      description:
        'Re-scans every registered source and runs the 7-step curation pipeline: queues, auto-match, enrichment, local music art, orphan reconciliation and completeness. Artwork sweep is its own job.',
      category: 'scans',
      enabled: true,
      cron: '0 4 * * *',
      running: true,
      queued: false,
      lastRunAt: '2026-12-30T04:00:00',
      lastStatus: 'success',
      lastDurationMs: 1294000,
      lastOk: 1204,
      lastFailed: 0,
      lastMessage:
        '1,204 files scanned · 18 new items · 3 drafts still unmatched · 0 orphans',
      progress: {
        status: 'running',
        // Step 1 of 7 in internal/job/libraryhealth (scan the sources). The
        // running run is a manual re-scan of the files.
        stepIndex: 1,
        stepTotal: 7,
        stepLabel: 'Scanning sources',
        currentItem: 'TV/Severance/Season 02/S02E07 - Chikhai Bardo.mkv',
        done: 842,
        total: 1204,
        ok: 831,
        failed: 3,
        elapsedMs: 360000,
      },
      history: [
        {
          id: 'exec-saude-1',
          trigger: 'manual',
          status: 'running',
          startedAt: '2026-12-30T09:36:00',
          durationMs: null,
          ok: 831,
          failed: 3,
          message:
            'Scanning sources · 842 of 1,204 files · current: S02E07 - Chikhai Bardo.mkv',
        },
        {
          id: 'exec-saude-2',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-30T04:00:00',
          durationMs: 1294000,
          ok: 1204,
          failed: 0,
          message:
            '1,204 files scanned · 18 new items · 3 drafts still unmatched · 0 orphans',
        },
        {
          id: 'exec-saude-3',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-29T04:00:00',
          durationMs: 1148000,
          ok: 1186,
          failed: 0,
          message: '1,186 files scanned · 9 new items · 0 orphans',
        },
        {
          id: 'exec-saude-4',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-28T04:00:00',
          durationMs: 1180000,
          ok: 1180,
          failed: 0,
          message:
            '1,180 files scanned · 6 new items · 2 drafts still unmatched · 0 orphans',
        },
      ],
    },
    {
      id: 'artwork_sweep',
      name: 'Artwork sweep',
      shortName: 'Artwork sweep',
      description:
        'Fetches the artwork inventory of identified entities that are due for a check, using the active artwork providers for each entity type.',
      category: 'enrichment',
      enabled: true,
      cron: '30 4 * * *',
      running: false,
      queued: false,
      lastRunAt: '2026-12-30T04:30:00',
      lastStatus: 'error',
      lastDurationMs: 72000,
      lastOk: 0,
      lastFailed: 0,
      lastBrief: 'database is locked (SQLITE_BUSY)',
      lastMessage: ARTWORK_LOCK_ERROR,
      progress: null,
      history: [
        {
          id: 'exec-art-1',
          trigger: 'schedule',
          status: 'error',
          startedAt: '2026-12-30T04:30:00',
          durationMs: 72000,
          ok: 0,
          failed: 0,
          message: ARTWORK_LOCK_ERROR,
        },
        {
          id: 'exec-art-2',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-29T04:30:00',
          durationMs: 1140000,
          ok: 1284,
          failed: 12,
          message:
            '1,451 entities checked: 1,284 found, 155 empty, 12 error.',
        },
        {
          id: 'exec-art-3',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-28T04:30:00',
          durationMs: 1080000,
          ok: 1271,
          failed: 6,
          message: '1,438 entities checked: 1,271 found, 161 empty, 6 error.',
        },
        {
          id: 'exec-art-4',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-27T04:30:00',
          durationMs: 1260000,
          ok: 1239,
          failed: 6,
          message: '1,402 entities checked: 1,239 found, 157 empty, 6 error.',
        },
      ],
    },
    {
      id: 'midias_faltantes',
      name: 'Materialize missing media',
      shortName: 'Materialize media',
      description:
        'Writes resolved artwork and .nfo sidecars into the real library folders for items whose media file is present. Never deletes anything.',
      category: 'enrichment',
      enabled: true,
      cron: '0 5 * * *',
      running: false,
      queued: false,
      lastRunAt: '2026-12-30T05:00:00',
      lastStatus: 'success',
      lastDurationMs: 724000,
      lastOk: 1204,
      lastFailed: 2,
      lastMessage:
        '1,204 artworks and 689 NFO files written into library folders; 2 items skipped (read-only folder).',
      progress: null,
      history: [
        {
          id: 'exec-mid-1',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-30T05:00:00',
          durationMs: 724000,
          ok: 1204,
          failed: 2,
          message:
            '1,204 artworks and 689 NFO files written into library folders; 2 items skipped (read-only folder).',
        },
        {
          id: 'exec-mid-2',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-29T05:00:00',
          durationMs: 712000,
          ok: 1198,
          failed: 0,
          message: '1,198 artworks and 687 NFO files written into library folders.',
        },
        {
          id: 'exec-mid-3',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-28T05:00:00',
          durationMs: 730000,
          ok: 1190,
          failed: 0,
          message: '1,190 artworks and 681 NFO files written into library folders.',
        },
        {
          id: 'exec-mid-4',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-27T05:00:00',
          durationMs: 705000,
          ok: 1182,
          failed: 0,
          message: '1,182 artworks and 675 NFO files written into library folders.',
        },
      ],
    },
    {
      id: 'trailer_tema_faltantes',
      name: 'Missing trailers and theme songs',
      shortName: 'Trailers & themes',
      description:
        'Scans the library and downloads missing trailers (TMDB/TheTVDB) and theme songs (ThemerrDB) with yt-dlp when a candidate exists and the local file is still absent.',
      category: 'enrichment',
      enabled: false,
      cron: '30 4 * * *',
      running: false,
      queued: false,
      lastRunAt: '2026-12-26T04:30:00',
      lastStatus: 'success',
      lastDurationMs: 1100000,
      lastOk: 23,
      lastFailed: 0,
      lastMessage:
        '14 trailers and 9 theme songs downloaded with yt-dlp; 3 items had no candidate.',
      progress: null,
      history: [
        {
          id: 'exec-trl-1',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-26T04:30:00',
          durationMs: 1100000,
          ok: 23,
          failed: 0,
          message:
            '14 trailers and 9 theme songs downloaded with yt-dlp; 3 items had no candidate.',
        },
        {
          id: 'exec-trl-2',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-25T04:30:00',
          durationMs: 945000,
          ok: 19,
          failed: 0,
          message:
            '11 trailers and 8 theme songs downloaded; 4 items had no candidate.',
        },
        {
          id: 'exec-trl-3',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-24T04:30:00',
          durationMs: 1270000,
          ok: 26,
          failed: 0,
          message:
            '16 trailers and 10 theme songs downloaded; 2 items had no candidate.',
        },
        {
          id: 'exec-trl-4',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-23T04:30:00',
          durationMs: 870000,
          ok: 17,
          failed: 0,
          message:
            '10 trailers and 7 theme songs downloaded; 3 items had no candidate.',
        },
      ],
    },
    {
      id: 'sugerir_identidades',
      name: 'Suggest identities for unmatched series',
      shortName: 'Identity suggestions',
      description:
        'Re-scores series flagged with an incompatible tree using the current rules and rewrites the alert with the best candidate. Never changes the identity on its own.',
      category: 'enrichment',
      enabled: false,
      cron: '0 5 * * *',
      running: false,
      queued: false,
      lastRunAt: '2026-12-26T05:00:00',
      lastStatus: 'success',
      lastDurationMs: 184000,
      lastOk: 12,
      lastFailed: 0,
      lastMessage:
        '12 flagged series re-scored; 4 alerts updated with a stronger candidate; 0 identities changed.',
      progress: null,
      history: [
        {
          id: 'exec-sug-1',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-26T05:00:00',
          durationMs: 184000,
          ok: 12,
          failed: 0,
          message:
            '12 flagged series re-scored; 4 alerts updated with a stronger candidate; 0 identities changed.',
        },
        {
          id: 'exec-sug-2',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-25T05:00:00',
          durationMs: 178000,
          ok: 9,
          failed: 0,
          message:
            '9 flagged series re-scored; 2 alerts updated; 0 identities changed.',
        },
        {
          id: 'exec-sug-3',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-24T05:00:00',
          durationMs: 161000,
          ok: 7,
          failed: 0,
          message:
            '7 flagged series re-scored; 1 alert updated; 0 identities changed.',
        },
        {
          id: 'exec-sug-4',
          trigger: 'schedule',
          status: 'success',
          startedAt: '2026-12-23T05:00:00',
          durationMs: 172000,
          ok: 8,
          failed: 0,
          message:
            '8 flagged series re-scored; 2 alerts updated; 0 identities changed.',
        },
      ],
    },
    {
      id: 'backup_vacuum',
      name: 'Database backup (VACUUM INTO)',
      shortName: 'Database backup',
      description:
        'Creates a consistent database snapshot with VACUUM INTO and rotates old copies, keeping the 7 most recent backups.',
      category: 'maintenance',
      enabled: false,
      cron: '0 3 * * *',
      running: false,
      queued: false,
      lastRunAt: null,
      lastStatus: null,
      lastDurationMs: null,
      lastOk: null,
      lastFailed: null,
      lastMessage: null,
      progress: null,
      history: [],
    },
  ];

  var state = {
    selectedId: null,
    dialogJobId: null,
    dialogOpenerId: null,
    sheetOpen: false,
    filter: 'all',
    screenState: 'ready',
    freshnessLabel: 'Updated 2s ago',
    expandedMessages: new Set(),
    cronDrafts: {},
    cronFeedback: {},
    historyOpen: {},
    historyLoaded: {},
    historyLoading: {},
    historyError: {},
    confirmJobId: null,
    suppressADialogClose: false,
    suppressBDialogClose: false,
    bSheetOpenerKey: null,
    runOpenerKey: null,
    pendingRunFocusKey: null,
  };

  var SCREEN_STATES = { loading: true, error: true, empty: true };

  function isScreenState(value) {
    return Boolean(SCREEN_STATES[value]);
  }

  function getJob(id) {
    for (var i = 0; i < JOBS.length; i += 1) {
      if (JOBS[i].id === id) return JOBS[i];
    }
    return null;
  }

  function runningJob() {
    for (var i = 0; i < JOBS.length; i += 1) {
      if (JOBS[i].running) return JOBS[i];
    }
    return null;
  }

  /* ---------------------------------------------------------------------- */
  /* Shared fragments                                                       */
  /* ---------------------------------------------------------------------- */

  function jobBadge(job) {
    if (job.queued) {
      return (
        '<span class="badge badge-secondary">' +
        icon('clock', 12) +
        'Queued</span>'
      );
    }
    if (job.running) {
      return (
        '<span class="badge badge-running">' +
        icon('loader', 12, 'spinner') +
        'Running</span>'
      );
    }
    if (job.enabled) {
      return (
        '<span class="badge badge-secondary"><span class="badge-dot"></span>Enabled</span>'
      );
    }
    if (!job.cron) {
      return '<span class="badge badge-outline">Manual only</span>';
    }
    return '<span class="badge badge-outline">Disabled</span>';
  }

  function lastResultInfo(job) {
    if (!job.lastRunAt || !job.lastStatus) {
      return {
        icon: icon('clock', 13),
        status: 'Never ran',
        time: '',
        meta: '',
      };
    }
    var ok = job.lastStatus === 'success';
    var metaParts = [fmtDuration(job.lastDurationMs), countsText(job.lastOk, job.lastFailed)].filter(Boolean);
    return {
      icon: ok
        ? icon('circleCheck', 13, 'result-icon--ok')
        : icon('circleX', 13, 'result-icon--error'),
      status: ok ? 'Succeeded' : 'Failed',
      time: formatStamp(job.lastRunAt),
      meta: metaParts.join(' · '),
    };
  }

  function isHistoryOpen(jobId) {
    return state.historyOpen[jobId] !== false;
  }

  function isExpanded(msgKey) {
    return state.expandedMessages.has(msgKey);
  }

  function needsMessageToggle(job) {
    return Boolean(job.lastMessage && job.lastMessage.length > 120);
  }

  function renderProgressPanel(job) {
    var p = job.progress;
    if (!p) return '';
    var pct = p.total > 0 ? Math.round((p.done / p.total) * 100) : 0;
    var elapsed = fmtDuration(p.elapsedMs);
    return (
      '<div class="progress-panel" role="group" aria-label="Live progress">' +
      '<div class="progress-panel__top">' +
      '<span class="progress-panel__step">Step ' +
      p.stepIndex +
      ' of ' +
      p.stepTotal +
      ' · ' +
      esc(p.stepLabel) +
      '</span>' +
      '<span class="progress-panel__pct">' +
      pct +
      '%</span>' +
      '</div>' +
      '<div class="progress" role="progressbar" aria-label="' +
      esc(job.name) +
      ' progress" aria-valuemin="0" aria-valuemax="' +
      p.total +
      '" aria-valuenow="' +
      p.done +
      '" aria-valuetext="' +
      fmtNum(p.done) +
      ' of ' +
      fmtNum(p.total) +
      ' files">' +
      '<div class="progress__bar" style="width:' +
      pct +
      '%"></div>' +
      '</div>' +
      '<div class="progress-panel__stats">' +
      '<span><strong>' +
      fmtNum(p.done) +
      '</strong> of ' +
      fmtNum(p.total) +
      ' files</span>' +
      '<span>' +
      fmtNum(p.ok) +
      ' ok · ' +
      fmtNum(p.failed) +
      ' failed</span>' +
      (elapsed ? '<span>running for ' + esc(elapsed) + '</span>' : '') +
      '</div>' +
      (p.currentItem
        ? '<div class="progress-panel__current"><span>Now:</span><code>' +
          esc(p.currentItem) +
          '</code></div>'
        : '') +
      '</div>'
    );
  }

  function renderLastResult(job, opts) {
    opts = opts || {};
    if (!job.lastRunAt) {
      return '<p class="last-result">' + icon('clock', 13) + ' Never ran</p>';
    }
    var ok = job.lastStatus === 'success';
    var parts = [fmtDuration(job.lastDurationMs), countsText(job.lastOk, job.lastFailed)].filter(Boolean);
    return (
      '<div class="last-result">' +
      (ok
        ? icon('circleCheck', 13, 'result-icon--ok')
        : icon('circleX', 13, 'result-icon--error')) +
      '<span class="last-result__status' +
      (ok ? '' : ' last-result__status--error') +
      '">' +
      (ok ? 'Succeeded' : 'Failed') +
      '</span>' +
      (opts.hideTime
        ? ''
        : '<span>· ' + esc(formatStamp(job.lastRunAt)) + '</span>') +
      (parts.length ? '<span>· ' + esc(parts.join(' · ')) + '</span>' : '') +
      '</div>'
    );
  }

  function renderMessageBlock(job, prefix) {
    if (!job.lastMessage) return '';
    var long = needsMessageToggle(job);
    var msgKey = prefix + ':' + job.id;
    var expanded = isExpanded(msgKey);
    var msgId = prefix + '-msg-' + job.id;
    return (
      '<div class="message-block' +
      (job.lastStatus === 'error' ? ' message-block--error' : '') +
      '">' +
      '<div class="message-block__label">Last message</div>' +
      '<p class="message-text' +
      (expanded ? ' is-expanded' : '') +
      '" id="' +
      msgId +
      '">' +
      esc(job.lastMessage) +
      '</p>' +
      (long
        ? '<button type="button" class="link-btn" data-action="toggle-message" data-msg-key="' +
          esc(msgKey) +
          '" data-target="' +
          msgId +
          '" data-expand-label="Show full message" aria-expanded="' +
          expanded +
          '" aria-controls="' +
          msgId +
          '">' +
          (expanded ? 'Show less' : 'Show full message') +
          '</button>'
        : '') +
      '</div>'
    );
  }

  function renderHistoryBody(job, prefix) {
    if (state.historyLoading[job.id]) {
      return (
        '<div class="history-loading" role="status">' +
        icon('loader', 14, 'spinner') +
        ' Loading the history…</div>'
      );
    }
    if (state.historyError[job.id]) {
      return (
        '<div class="history-error" role="alert">' +
        '<p class="history-error__title">Could not load the history</p>' +
        '<p class="history-error__desc">The jobs service did not return the run history for this job.</p>' +
        '<button type="button" class="btn btn-outline btn-sm" data-action="retry-history" data-job="' +
        job.id +
        '" data-focus-key="history-retry-' +
        prefix +
        '-' +
        job.id +
        '">' +
        icon('refresh', 13) +
        ' Retry</button>' +
        '</div>'
      );
    }
    if (!state.historyLoaded[job.id]) {
      return (
        '<div class="history-loading" role="status">' +
        icon('loader', 14, 'spinner') +
        ' Loading the history…</div>'
      );
    }
    if (!job.history.length) {
      return (
        '<p class="history-empty">No execution recorded yet.</p>'
      );
    }
    var rows = job.history
      .map(function (exec) {
        var status =
          exec.status === 'running'
            ? '<span class="badge badge-secondary badge-xs">' +
              icon('loader', 10, 'spinner') +
              'Running</span>'
            : exec.status === 'success'
              ? '<span class="badge badge-success badge-xs">' +
                icon('circleCheck', 10) +
                'Success</span>'
              : '<span class="badge badge-error badge-xs">' +
                icon('circleX', 10) +
                'Error</span>';
        var trigger =
          exec.trigger === 'schedule'
            ? '<span class="badge badge-outline badge-xs">Scheduled</span>'
            : '<span class="badge badge-outline badge-xs">Manual</span>';
        var duration = fmtDuration(exec.durationMs);
        var counts = countsText(exec.ok, exec.failed);
        return (
          '<div class="history-row" role="listitem">' +
          '<div class="history-row__meta">' +
          '<span class="history-row__time">' +
          esc(formatStamp(exec.startedAt)) +
          '</span>' +
          trigger +
          status +
          (duration ? '<span>' + esc(duration) + '</span>' : '') +
          (counts ? '<span>' + esc(counts) + '</span>' : '') +
          '</div>' +
          (exec.message
            ? '<p class="history-row__message">' + esc(exec.message) + '</p>'
            : '') +
          '</div>'
        );
      })
      .join('');
    return (
      '<div class="history-panel" role="list" aria-label="Run history of ' +
      esc(job.name) +
      '">' +
      rows +
      '</div>'
    );
  }

  function renderJobDetails(job, prefix, closeAction) {
    var cat = CATEGORIES[job.category] || { label: job.category };
    var histOpen = isHistoryOpen(job.id);
    var feedback = state.cronFeedback[job.id];
    var saving = feedback && feedback.type === 'saving';
    var draft =
      state.cronDrafts[job.id] !== undefined
        ? state.cronDrafts[job.id]
        : job.cron || '';
    var invalid = Boolean(feedback && feedback.type === 'error');
    var feedbackHtml = '';
    if (feedback && feedback.type === 'error') {
      feedbackHtml =
        '<p class="field-error" role="alert">' +
        icon('triangleAlert', 13) +
        '<span>' +
        esc(feedback.message) +
        '</span></p>';
    } else if (feedback && feedback.type === 'success') {
      feedbackHtml =
        '<p class="field-success" role="status">' + esc(feedback.message) + '</p>';
    }
    var runDisabled = job.running || job.queued;
    var runLabel = job.queued ? 'Queued…' : job.running ? 'Running…' : 'Run now';
    return (
      '<div class="job-details">' +
      '<div class="job-details__head">' +
      '<div class="job-details__heading">' +
      '<div class="job-details__eyebrow">' +
      icon(job.category === 'scans' ? 'library' : job.category === 'maintenance' ? 'briefcase' : 'sliders', 12) +
      '<span>' +
      esc(cat.label) +
      '</span></div>' +
      '<h2 class="job-details__title" id="' +
      prefix +
      '-title-' +
      job.id +
      '">' +
      esc(job.name) +
      '</h2>' +
      '<code class="job-details__id">' +
      esc(job.id) +
      '</code>' +
      '</div>' +
      '<button type="button" class="btn btn-ghost btn-icon btn-sm" data-action="' +
      closeAction +
      '" data-focus-key="sheet-close" aria-label="Close job details">' +
      icon('x', 16) +
      '</button>' +
      '</div>' +
      '<div class="job-details__body">' +
      '<p class="job-details__desc">' +
      esc(job.description) +
      '</p>' +
      '<div class="badge-row">' +
      jobBadge(job) +
      (job.lastStatus === 'error'
        ? '<span class="badge badge-error">' +
          icon('circleX', 12) +
          'Last run failed</span>'
        : '') +
      (job.cron && !job.enabled
        ? '<span class="badge badge-outline">Cron kept</span>'
        : '') +
      '</div>' +
      (job.running && job.progress ? renderProgressPanel(job) : '') +
      '<div class="stats-grid">' +
      '<div class="stat"><div class="stat__label">' +
      icon('calendarClock', 11) +
      'Next run</div><div class="stat__value">' +
      esc(nextRunDisplay(job)) +
      '</div></div>' +
      '<div class="stat"><div class="stat__label">' +
      icon('history', 11) +
      'Last run</div><div class="stat__value">' +
      (job.lastRunAt ? esc(formatStamp(job.lastRunAt)) : 'Never') +
      '</div></div>' +
      '</div>' +
      renderLastResult(job, { hideTime: true }) +
      renderMessageBlock(job, prefix) +
      '<div class="details-rule"></div>' +
      '<div class="inspector-section">' +
      '<div class="switch-row">' +
      '<div class="switch-copy">' +
      '<span class="switch-label" id="' +
      prefix +
      '-switch-label-' +
      job.id +
      '">Automatic schedule</span>' +
      '<span class="switch-hint">' +
      (job.enabled
        ? job.cron
          ? 'Runs on the cron schedule below.'
          : 'Enabled, but no cron is saved; add one below.'
        : job.cron
          ? 'Off means manual only; the cron value is kept.'
          : 'Off means manual only; no cron saved.') +
      '</span>' +
      '</div>' +
      '<button type="button" class="switch" role="switch" aria-checked="' +
      job.enabled +
      '" aria-labelledby="' +
      prefix +
      '-switch-label-' +
      job.id +
      '" data-action="toggle-schedule" data-job="' +
      job.id +
      '" data-focus-key="switch-' +
      job.id +
      '"></button>' +
      '</div>' +
      '<form class="cron-form" data-cron-form data-job="' +
      job.id +
      '" novalidate>' +
      '<label class="field-label" for="' +
      prefix +
      '-cron-' +
      job.id +
      '">Cron schedule</label>' +
      '<div class="cron-row">' +
      '<input class="input" id="' +
      prefix +
      '-cron-' +
      job.id +
      '" name="cron" type="text" inputmode="text" autocomplete="off" spellcheck="false" value="' +
      esc(draft) +
      '" placeholder="0 3 * * * (empty = manual only)" aria-describedby="' +
      prefix +
      '-cron-hint-' +
      job.id +
      '"' +
      (invalid ? ' aria-invalid="true"' : '') +
      ' data-cron-input data-job="' +
      job.id +
      '">' +
      '<button type="submit" class="btn btn-outline btn-sm" data-focus-key="cron-save-' +
      job.id +
      '"' +
      (saving ? ' disabled' : '') +
      '>' +
      (saving ? 'Saving…' : 'Save schedule') +
      '</button>' +
      '</div>' +
      '<div class="field-hint" id="' +
      prefix +
      '-cron-hint-' +
      job.id +
      '">5 fields (minute hour day month weekday) · empty clears the cron; the toggle keeps its value.</div>' +
      feedbackHtml +
      '</form>' +
      '<button type="button" class="btn btn-primary btn-block" data-action="run-now" data-job="' +
      job.id +
      '" data-focus-key="run-' +
      job.id +
      '"' +
      (runDisabled ? ' disabled' : '') +
      '>' +
      icon(runDisabled ? 'loader' : 'play', 15, job.running ? 'spinner' : '') +
      ' ' +
      runLabel +
      '</button>' +
      '</div>' +
      '<div class="details-rule"></div>' +
      '<div class="inspector-section">' +
      '<div class="history-head">' +
      '<button type="button" class="btn btn-ghost btn-sm" data-action="toggle-history" data-job="' +
      job.id +
      '" data-focus-key="history-' +
      job.id +
      '" aria-expanded="' +
      histOpen +
      '" aria-controls="' +
      prefix +
      '-history-' +
      job.id +
      '">' +
      icon('history', 14) +
      ' ' +
      (histOpen ? 'Hide history' : 'Show history') +
      '</button>' +
      '<span class="history-count">' +
      job.history.length +
      ' run' +
      (job.history.length === 1 ? '' : 's') +
      '</span>' +
      '</div>' +
      '<div id="' +
      prefix +
      '-history-' +
      job.id +
      '">' +
      (histOpen ? renderHistoryBody(job, prefix) : '') +
      '</div>' +
      '</div>' +
      '</div>' +
      '</div>'
    );
  }

  function renderScreenState() {
    if (state.screenState === 'loading') {
      return (
        '<div class="screen-state state-panel" role="status" aria-live="polite">' +
        '<div class="state-panel__loading">' +
        icon('loader', 18, 'spinner') +
        '<span>Loading the jobs…</span>' +
        '</div></div>'
      );
    }
    if (state.screenState === 'error') {
      return (
        '<div class="screen-state state-panel" role="alert">' +
        '<div class="state-panel__icon state-panel__icon--error">' +
        icon('triangleAlert', 18) +
        '</div>' +
        '<div class="state-panel__title state-panel__title--error">Could not load the jobs</div>' +
        '<p class="state-panel__desc">The jobs service did not respond. Check that the API is running, then try again.</p>' +
        '<button type="button" class="btn btn-outline btn-sm" data-action="retry-load">' +
        icon('refresh', 14) +
        ' Retry</button>' +
        '</div>'
      );
    }
    return (
      '<div class="screen-state state-panel" role="status">' +
      '<div class="state-panel__icon">' +
      icon('briefcase', 18) +
      '</div>' +
      '<div class="state-panel__title">No jobs registered</div>' +
      '<p class="state-panel__desc">New jobs appear here once the backend registers them.</p>' +
      '</div>'
    );
  }

  /* ---------------------------------------------------------------------- */
  /* History loading simulation                                             */
  /* ---------------------------------------------------------------------- */

  function ensureHistoryLoaded(jobId) {
    if (state.historyLoaded[jobId] || state.historyLoading[jobId]) return;
    if (state.historyError[jobId]) return;
    if (!isHistoryOpen(jobId)) return;
    state.historyLoading[jobId] = true;
    window.setTimeout(function () {
      state.historyLoading[jobId] = false;
      state.historyLoaded[jobId] = true;
      renderVariant();
    }, 260);
  }

  function retryHistory(jobId) {
    var job = getJob(jobId);
    if (!job) return;
    delete state.historyError[jobId];
    state.historyLoaded[jobId] = false;
    state.historyLoading[jobId] = true;
    if (state.screenState === 'history-error') state.screenState = 'ready';
    // Focus stays on a meaningful control while the loading row is rendered,
    // then returns to the history toggle when the rows arrive.
    renderVariant({ focusKey: 'history-' + jobId });
    window.setTimeout(function () {
      state.historyLoading[jobId] = false;
      state.historyLoaded[jobId] = true;
      renderVariant({ focusKey: 'history-' + jobId });
      toast('History reloaded.', 'refresh');
    }, 260);
  }

  /* ---------------------------------------------------------------------- */
  /* Variant A — Control room                                               */
  /* ---------------------------------------------------------------------- */

  function renderARow(job) {
    var selected = state.selectedId === job.id;
    var last = lastResultInfo(job);
    var counts = countsText(job.lastOk, job.lastFailed);
    var lastText = job.lastRunAt
      ? 'Last run ' +
        formatStamp(job.lastRunAt) +
        (job.lastDurationMs ? ' · ' + fmtDuration(job.lastDurationMs) : '') +
        (counts ? ' · ' + counts : '')
      : 'Never run';
    var errorSnippet =
      job.lastStatus === 'error' && job.lastMessage
        ? '<span class="job-row__meta-item job-row__error">' +
          esc(job.lastMessage) +
          '</span>'
        : '';
    var nextItem = job.enabled && job.cron
      ? '<span class="job-row__meta-sep" aria-hidden="true">·</span>' +
        '<span class="job-row__meta-item">' +
        icon('clock', 12) +
        ' Next: ' +
        esc(nextRunDisplay(job)) +
        '</span>'
      : '';
    return (
      '<li><button type="button" class="job-row" data-action="select-job" data-job="' +
      job.id +
      '" data-focus-key="row-' +
      job.id +
      '" aria-pressed="' +
      selected +
      '">' +
      '<span class="job-row__content">' +
      '<span class="job-row__top">' +
      '<span class="job-row__name">' +
      esc(job.name) +
      '</span>' +
      jobBadge(job) +
      '</span>' +
      '<span class="job-row__desc">' +
      esc(job.description) +
      '</span>' +
      '<span class="job-row__meta">' +
      '<span class="job-row__meta-item">' +
      icon('calendarClock', 12) +
      ' ' +
      esc(scheduleSummary(job)) +
      '</span>' +
      nextItem +
      '<span class="job-row__meta-sep" aria-hidden="true">·</span>' +
      '<span class="job-row__meta-item">' +
      last.icon +
      ' ' +
      esc(lastText) +
      '</span>' +
      errorSnippet +
      '</span>' +
      '</span>' +
      '<span class="job-row__chevron">' +
      icon('chevronRight', 16) +
      '</span>' +
      '</button></li>'
    );
  }

  function renderAGroups() {
    return CATEGORY_ORDER.map(function (catId) {
      var jobs = JOBS.filter(function (j) {
        return j.category === catId;
      });
      if (!jobs.length) return '';
      var cat = CATEGORIES[catId];
      return (
        '<section class="job-group" aria-labelledby="a-group-' +
        catId +
        '">' +
        '<div class="group-head">' +
        '<h2 class="group-title" id="a-group-' +
        catId +
        '">' +
        esc(cat.label) +
        '</h2>' +
        '<span class="group-count">' +
        jobs.length +
        ' job' +
        (jobs.length === 1 ? '' : 's') +
        '</span>' +
        '</div>' +
        '<ul class="job-list" role="list">' +
        jobs.map(renderARow).join('') +
        '</ul>' +
        '</section>'
      );
    }).join('');
  }

  function renderOverviewA() {
    var running = runningJob();
    var runningHtml = '';
    if (running && running.progress) {
      var p = running.progress;
      var pct = p.total > 0 ? Math.round((p.done / p.total) * 100) : 0;
      var elapsed = fmtDuration(p.elapsedMs);
      runningHtml =
        '<article class="overview-card overview-card--running">' +
        '<div class="overview-card__head">' +
        '<span class="overview-label"><span class="live-dot" aria-hidden="true"></span>Running now</span>' +
        '<button type="button" class="overview-link" data-action="select-job" data-job="' +
        running.id +
        '">Inspect</button>' +
        '</div>' +
        '<div class="ov-job">' +
        esc(running.name) +
        '</div>' +
        '<div class="progress" role="progressbar" aria-label="' +
        esc(running.name) +
        ' progress" aria-valuemin="0" aria-valuemax="' +
        p.total +
        '" aria-valuenow="' +
        p.done +
        '" aria-valuetext="' +
        fmtNum(p.done) +
        ' of ' +
        fmtNum(p.total) +
        ' files"><div class="progress__bar" style="width:' +
        pct +
        '%"></div></div>' +
        '<div class="ov-meta"><strong>' +
        pct +
        '%</strong><span>' +
        fmtNum(p.done) +
        ' of ' +
        fmtNum(p.total) +
        ' files</span>' +
        (elapsed ? '<span>' + esc(elapsed) + ' elapsed</span>' : '') +
        '</div>' +
        '<div class="ov-step">Step ' +
        p.stepIndex +
        ' of ' +
        p.stepTotal +
        ' · ' +
        esc(p.stepLabel) +
        '</div>' +
        '</article>';
    } else {
      runningHtml =
        '<article class="overview-card">' +
        '<div class="overview-card__head"><span class="overview-label">' +
        icon('clock', 14) +
        'Running now</span></div>' +
        '<div class="ov-job">Nothing running</div>' +
        '<div class="ov-meta">The queue is idle.</div>' +
        '</article>';
    }

    var upcoming = JOBS.filter(function (j) {
      return j.enabled && j.cron && nextRunDate(j.cron);
    })
      .sort(function (a, b) {
        return nextRunDate(a.cron).getTime() - nextRunDate(b.cron).getTime();
      })
      .slice(0, 3);
    var upcomingHtml = upcoming.length
      ? upcoming
          .map(function (job) {
            var when = nextRunDate(job.cron);
            return (
              '<button type="button" class="next-item" data-action="select-job" data-job="' +
              job.id +
              '" aria-label="Inspect ' +
              esc(job.name) +
              '">' +
              '<span class="next-item__name">' +
              esc(job.shortName) +
              '</span>' +
              '<span class="next-item__when" title="' +
              esc(relativeFuture(when)) +
              '">' +
              esc(formatStamp(when)) +
              '</span></button>'
            );
          })
          .join('')
      : '<div class="ov-empty">No automatic runs scheduled.</div>';
    var scheduledCount = JOBS.filter(function (j) {
      return j.enabled && j.cron;
    }).length;

    var attentionHtml =
      '<div class="overview-card__head">' +
      '<span class="overview-label overview-label--error">' +
      icon('triangleAlert', 14) +
      'Needs attention</span>' +
      '</div>';
    var failedJobs = JOBS.filter(function (j) {
      return j.lastStatus === 'error';
    });
    if (failedJobs.length) {
      var first = failedJobs[0];
      var detail = first.lastFailed
        ? fmtNum(first.lastFailed) + ' items failed'
        : 'Last run failed';
      var brief = first.lastBrief
        ? first.lastBrief
        : first.lastMessage
          ? first.lastMessage.split(/[.;—]/)[0].trim()
          : '';
      attentionHtml +=
        '<div class="attention-title">' +
        failedJobs.length +
        ' failed run' +
        (failedJobs.length === 1 ? '' : 's') +
        '</div>' +
        '<div class="attention-job">' +
        esc(first.shortName) +
        ' · ' +
        esc(formatStamp(first.lastRunAt)) +
        (failedJobs.length > 1
          ? ' · +' + (failedJobs.length - 1) + ' more'
          : '') +
        '</div>' +
        '<div class="attention-detail">' +
        esc(brief ? detail + ' · ' + brief : detail) +
        '</div>' +
        '<div style="margin-top:auto"><button type="button" class="overview-link" data-action="select-job" data-job="' +
        first.id +
        '">Review</button></div>';
    } else {
      attentionHtml +=
        '<div class="attention-title">' +
        icon('circleCheck', 14) +
        'All clear</div>' +
        '<div class="attention-detail">No failed runs in the recent history.</div>';
    }

    return (
      '<section class="overview-strip" aria-label="Jobs overview">' +
      runningHtml +
      '<article class="overview-card">' +
      '<div class="overview-card__head"><span class="overview-label">' +
      icon('calendarClock', 14) +
      'Up next</span><span>' +
      scheduledCount +
      ' scheduled</span></div>' +
      '<div class="next-list">' +
      upcomingHtml +
      '</div>' +
      '</article>' +
      '<article class="overview-card">' +
      attentionHtml +
      '</article>' +
      '</section>'
    );
  }

  function renderAInspectorPlaceholder() {
    return (
      '<div class="inspector__placeholder">' +
      icon('panelRight', 24) +
      '<strong>Select a job</strong>' +
      '<span>Choose a row to inspect progress, schedule, and history.</span>' +
      '</div>'
    );
  }

  function renderA(opts) {
    opts = opts || {};
    var body = document.getElementById('screen-body');
    if (!body) return;
    updateFreshness();
    updatePreviewControls();
    if (isScreenState(state.screenState)) {
      body.innerHTML = renderScreenState();
      restoreFocus(opts.focusKey);
      return;
    }
    var inspectorHtml = state.selectedId
      ? renderJobDetails(getJob(state.selectedId), 'a-insp', 'close-inspector')
      : renderAInspectorPlaceholder();
    body.innerHTML =
      renderOverviewA() +
      '<div class="control-room">' +
      '<div class="job-groups">' +
      renderAGroups() +
      '</div>' +
      '<aside class="inspector" id="a-inspector" aria-label="Job inspector">' +
      inspectorHtml +
      '</aside>' +
      '</div>';

    var aDialog = document.getElementById('a-inspector-dialog');
    if (aDialog && aDialog.open && state.dialogJobId) {
      var prevScroll = 0;
      var prevScrollEl = aDialog.querySelector('.job-sheet__scroll');
      if (prevScrollEl) prevScroll = prevScrollEl.scrollTop;
      aDialog.innerHTML =
        '<div class="job-sheet__scroll">' +
        renderJobDetails(getJob(state.dialogJobId), 'a-sheet', 'close-inspector-sheet') +
        '</div>';
      var nextScrollEl = aDialog.querySelector('.job-sheet__scroll');
      if (nextScrollEl) nextScrollEl.scrollTop = prevScroll;
    }

    if (state.selectedId) ensureHistoryLoaded(state.selectedId);
    if (aDialog && aDialog.open && state.dialogJobId) ensureHistoryLoaded(state.dialogJobId);
    restoreFocus(opts.focusKey);
  }

  /* ---------------------------------------------------------------------- */
  /* Variant B — Operations board                                           */
  /* ---------------------------------------------------------------------- */

  function jobBadgeB(job) {
    if (job.queued) {
      return (
        '<span class="badge badge-secondary">' +
        icon('clock', 12) +
        'Queued</span>'
      );
    }
    if (job.lastStatus === 'error') {
      return (
        '<span class="badge badge-error">' +
        icon('circleX', 12) +
        'Failed</span>'
      );
    }
    if (!job.enabled) {
      return '<span class="badge badge-outline">Paused</span>';
    }
    if (!job.cron) {
      return '<span class="badge badge-outline">Manual only</span>';
    }
    return '';
  }

  function nextRunLabelB(job) {
    if (!job.cron) return 'Next run: —';
    if (!job.enabled) return 'Next run: —';
    var d = nextRunDate(job.cron);
    return d ? 'Next run: ' + formatStamp(d) : 'Next run: —';
  }

  function renderBCardResult(job) {
    if (!job.lastRunAt || !job.lastStatus) {
      return (
        '<div class="job-card__result">' +
        icon('clock', 13) +
        '<span>Never ran</span></div>'
      );
    }
    var ok = job.lastStatus === 'success';
    var duration = fmtDuration(job.lastDurationMs);
    return (
      '<div class="job-card__result' +
      (ok ? '' : ' job-card__result--error') +
      '">' +
      (ok
        ? icon('circleCheck', 13, 'result-icon--ok')
        : icon('circleX', 13, 'result-icon--error')) +
      '<span class="job-card__result-status">' +
      (ok ? 'Succeeded' : 'Failed') +
      '</span>' +
      '<span class="job-card__result-meta">' +
      esc(formatStamp(job.lastRunAt)) +
      (duration ? ' · ' + esc(duration) : '') +
      '</span></div>'
    );
  }

  function renderBCardError(job) {
    if (job.lastStatus !== 'error') return '';
    var brief = job.lastBrief
      ? job.lastBrief
      : job.lastMessage
        ? job.lastMessage.split(/[.;—]/)[0].trim()
        : 'Last run failed';
    return (
      '<p class="job-card__error" title="' +
      esc(job.lastMessage || brief) +
      '">' +
      icon('triangleAlert', 13) +
      '<span>' +
      esc(brief) +
      '</span></p>'
    );
  }

  function renderBanner(job) {
    if (!job || !job.progress) {
      return (
        '<section class="queue-idle" aria-label="Queue status">' +
        '<span class="queue-idle__dot" aria-hidden="true"></span>' +
        '<span>Queue idle</span>' +
        '<span class="queue-idle__sep" aria-hidden="true">·</span>' +
        '<span>Next scheduled job starts automatically</span>' +
        '</section>'
      );
    }
    var p = job.progress;
    var pct = p.total > 0 ? Math.round((p.done / p.total) * 100) : 0;
    var elapsed = fmtDuration(p.elapsedMs);
    var meta = [fmtNum(p.done) + ' of ' + fmtNum(p.total) + ' files'];
    if (p.failed > 0) meta.push(fmtNum(p.failed) + ' failed');
    if (elapsed) meta.push(elapsed + ' elapsed');
    return (
      '<section class="active-banner" aria-label="Running now">' +
      '<div class="active-banner__main">' +
      '<div class="active-banner__eyebrow">' +
      '<span class="live-dot live-dot--light" aria-hidden="true"></span>' +
      '<span>Running now</span>' +
      '</div>' +
      '<h2 class="active-banner__title">' +
      esc(job.name) +
      '</h2>' +
      '<div class="active-banner__row">' +
      '<div class="progress progress--light" role="progressbar" aria-label="' +
      esc(job.name) +
      ' progress" aria-valuemin="0" aria-valuemax="' +
      p.total +
      '" aria-valuenow="' +
      p.done +
      '" aria-valuetext="' +
      fmtNum(p.done) +
      ' of ' +
      fmtNum(p.total) +
      ' files">' +
      '<div class="progress__bar" style="width:' +
      pct +
      '%"></div>' +
      '</div>' +
      '<span class="active-banner__pct">' +
      pct +
      '%</span>' +
      '<button type="button" class="btn btn-inverse btn-sm" data-action="open-sheet" data-job="' +
      job.id +
      '" data-focus-key="b-banner-open" aria-haspopup="dialog" aria-label="Open ' +
      esc(job.name) +
      ' details">Open</button>' +
      '</div>' +
      '<p class="active-banner__step">Step ' +
      p.stepIndex +
      ' of ' +
      p.stepTotal +
      ' · ' +
      esc(p.stepLabel) +
      ' · ' +
      esc(meta.join(' · ')) +
      '</p>' +
      '</div></section>'
    );
  }

  function filteredJobs() {
    if (state.filter === 'all') return JOBS.slice();
    return JOBS.filter(function (j) {
      return j.category === state.filter;
    });
  }

  function boardSummaryB(scope) {
    var running = 0;
    var failed = 0;
    var scheduled = 0;
    var paused = 0;
    scope.forEach(function (job) {
      if (job.running) running += 1;
      else if (job.lastStatus === 'error') failed += 1;
      else if (!job.enabled) paused += 1;
      else scheduled += 1;
    });
    var parts = [];
    if (running) parts.push(running + ' running');
    if (failed) parts.push(failed + ' failed');
    if (scheduled) parts.push(scheduled + ' scheduled');
    if (paused) parts.push(paused + ' paused');
    return parts.join(' · ');
  }

  function renderBFilter() {
    var chips = [{ id: 'all', label: 'All' }].concat(
      CATEGORY_ORDER.map(function (catId) {
        return { id: catId, label: CATEGORIES[catId].short };
      }),
    );
    var scope =
      state.filter === 'all'
        ? JOBS
        : JOBS.filter(function (j) {
            return j.category === state.filter;
          });
    return (
      '<div class="board-toolbar">' +
      '<div class="filter-group" role="group" aria-label="Filter jobs by category">' +
      chips
        .map(function (chip) {
          var active = state.filter === chip.id;
          return (
            '<button type="button" class="filter-chip" data-action="filter-category" data-category="' +
            chip.id +
            '" data-focus-key="filter-' +
            chip.id +
            '" aria-pressed="' +
            active +
            '">' +
            (active ? icon('check', 12) : '') +
            esc(chip.label) +
            '</button>'
          );
        })
        .join('') +
      '</div>' +
      '<span class="board-summary" role="status" aria-live="polite">' +
      esc(boardSummaryB(scope)) +
      '</span>' +
      '</div>'
    );
  }

  function renderBCard(job) {
    var statusBadge = jobBadgeB(job);
    var runDisabled = job.running || job.queued;
    var runLabel = job.queued ? 'Queued…' : job.running ? 'Running…' : 'Run';
    return (
      '<article class="job-card' +
      (job.lastStatus === 'error' ? ' job-card--failed' : '') +
      '" aria-labelledby="b-card-title-' +
      job.id +
      '">' +
      '<div class="job-card__top">' +
      '<h3 class="job-card__title" id="b-card-title-' +
      job.id +
      '">' +
      '<button type="button" class="job-card__open" data-action="open-sheet" data-job="' +
      job.id +
      '" data-focus-key="b-open-' +
      job.id +
      '" aria-haspopup="dialog" aria-label="Open ' +
      esc(job.name) +
      ' details">' +
      esc(job.name) +
      '</button>' +
      '</h3>' +
      statusBadge +
      '</div>' +
      renderBCardResult(job) +
      renderBCardError(job) +
      '<div class="job-card__footer">' +
      '<span class="job-card__next">' +
      esc(nextRunLabelB(job)) +
      '</span>' +
      '<button type="button" class="btn btn-outline btn-sm" data-action="run-now" data-job="' +
      job.id +
      '" data-focus-key="b-run-' +
      job.id +
      '"' +
      (runDisabled ? ' disabled' : '') +
      '>' +
      icon(runDisabled ? 'loader' : 'play', 14, job.queued ? 'spinner' : '') +
      ' ' +
      runLabel +
      '</button>' +
      '</div>' +
      '</article>'
    );
  }

  function renderBHistoryBody(job) {
    if (state.historyError[job.id]) {
      return (
        '<div class="history-error" role="alert">' +
        '<p class="history-error__title">Could not load the history</p>' +
        '<p class="history-error__desc">The jobs service did not return the run history for this job.</p>' +
        '<button type="button" class="btn btn-outline btn-sm" data-action="retry-history" data-job="' +
        job.id +
        '" data-focus-key="history-retry-b-' +
        job.id +
        '">' +
        icon('refresh', 13) +
        ' Retry</button>' +
        '</div>'
      );
    }
    if (state.historyLoading[job.id] || !state.historyLoaded[job.id]) {
      return (
        '<div class="history-loading" role="status">' +
        '<span class="sr-only">Loading the history…</span>' +
        '<div class="history-skeleton" aria-hidden="true">' +
        '<span></span><span></span></div>' +
        '</div>'
      );
    }
    if (!job.history.length) {
      return '<p class="history-empty">No runs recorded yet.</p>';
    }
    var rows = job.history
      .map(function (exec) {
        var status =
          exec.status === 'running'
            ? '<span class="badge badge-secondary badge-xs">' +
              icon('loader', 10, 'spinner') +
              'Running</span>'
            : exec.status === 'success'
              ? '<span class="badge badge-success badge-xs">' +
                icon('circleCheck', 10) +
                'Success</span>'
              : '<span class="badge badge-error badge-xs">' +
                icon('circleX', 10) +
                'Error</span>';
        var trigger =
          exec.trigger === 'schedule'
            ? '<span class="badge badge-outline badge-xs">Scheduled</span>'
            : '<span class="badge badge-outline badge-xs">Manual</span>';
        var duration = fmtDuration(exec.durationMs);
        var counts = countsText(exec.ok, exec.failed);
        return (
          '<div class="history-row" role="listitem">' +
          '<div class="history-row__meta">' +
          '<span class="history-row__time">' +
          esc(formatStamp(exec.startedAt)) +
          '</span>' +
          trigger +
          status +
          (duration ? '<span>' + esc(duration) + '</span>' : '') +
          (counts ? '<span>' + esc(counts) + '</span>' : '') +
          '</div>' +
          (exec.message
            ? '<p class="history-row__message">' + esc(exec.message) + '</p>'
            : '') +
          '</div>'
        );
      })
      .join('');
    return (
      '<div class="history-panel" role="list" aria-label="Run history of ' +
      esc(job.name) +
      '">' +
      rows +
      '</div>'
    );
  }

  function renderBLastBlock(job) {
    if (job.running && job.progress) {
      var p = job.progress;
      var pct = p.total > 0 ? Math.round((p.done / p.total) * 100) : 0;
      var elapsed = fmtDuration(p.elapsedMs);
      var runningMeta = [fmtNum(p.done) + ' of ' + fmtNum(p.total) + ' files'];
      if (p.failed > 0) runningMeta.push(fmtNum(p.failed) + ' failed');
      if (elapsed) runningMeta.push(elapsed + ' elapsed');
      return (
        '<div class="b-last b-last--running">' +
        '<div class="b-last__line">' +
        icon('loader', 14, 'spinner') +
        '<span class="b-last__status">Running</span>' +
        '<span class="b-last__meta">Step ' +
        p.stepIndex +
        ' of ' +
        p.stepTotal +
        ' · ' +
        esc(p.stepLabel) +
        '</span>' +
        '</div>' +
        '<div class="progress" aria-hidden="true">' +
        '<div class="progress__bar" style="width:' +
        pct +
        '%"></div>' +
        '</div>' +
        '<p class="b-last__meta">' +
        esc(runningMeta.join(' · ')) +
        ' · ' +
        pct +
        '%</p>' +
        '</div>'
      );
    }
    if (!job.lastRunAt || !job.lastStatus) {
      return (
        '<p class="b-last__empty">' +
        icon('clock', 14) +
        '<span>Never ran</span></p>'
      );
    }
    var ok = job.lastStatus === 'success';
    var parts = [fmtDuration(job.lastDurationMs), countsText(job.lastOk, job.lastFailed)].filter(Boolean);
    return (
      '<div class="b-last' +
      (ok ? '' : ' b-last--error') +
      '">' +
      '<div class="b-last__line">' +
      (ok
        ? icon('circleCheck', 14, 'result-icon--ok')
        : icon('circleX', 14, 'result-icon--error')) +
      '<span class="b-last__status' +
      (ok ? '' : ' b-last__status--error') +
      '">' +
      (ok ? 'Succeeded' : 'Failed') +
      '</span>' +
      '<span class="b-last__meta">' +
      esc(formatStamp(job.lastRunAt)) +
      (parts.length ? ' · ' + esc(parts.join(' · ')) : '') +
      '</span>' +
      '</div>' +
      (job.lastMessage
        ? '<p class="b-last__message">' + esc(job.lastMessage) + '</p>'
        : '') +
      '</div>'
    );
  }

  function renderBRunButton(job, focusKey) {
    var disabled = job.running || job.queued;
    var label = job.queued ? 'Queued…' : job.running ? 'Running…' : 'Run now';
    return (
      '<button type="button" class="btn btn-primary btn-block" data-action="run-now" data-job="' +
      job.id +
      '" data-focus-key="' +
      focusKey +
      '"' +
      (disabled ? ' disabled' : '') +
      '>' +
      icon(job.running || job.queued ? 'loader' : 'play', 15, job.running ? 'spinner' : '') +
      ' ' +
      label +
      '</button>'
    );
  }

  function renderBDetails(job) {
    var cat = CATEGORIES[job.category] || { label: job.category };
    var histOpen = isHistoryOpen(job.id);
    var feedback = state.cronFeedback[job.id];
    var saving = feedback && feedback.type === 'saving';
    var draft =
      state.cronDrafts[job.id] !== undefined
        ? state.cronDrafts[job.id]
        : job.cron || '';
    var invalid = Boolean(feedback && feedback.type === 'error');
    var feedbackHtml = '';
    if (feedback && feedback.type === 'error') {
      feedbackHtml =
        '<p class="field-error" role="alert">' +
        icon('triangleAlert', 13) +
        '<span>' +
        esc(feedback.message) +
        '</span></p>';
    } else if (feedback && feedback.type === 'success') {
      feedbackHtml =
        '<p class="field-success" role="status">' + esc(feedback.message) + '</p>';
    }
    var historyLoaded =
      Boolean(state.historyLoaded[job.id]) &&
      !state.historyLoading[job.id] &&
      !state.historyError[job.id];
    var historyCount =
      historyLoaded && job.history.length > 0
        ? job.history.length + ' run' + (job.history.length === 1 ? '' : 's')
        : '';
    var nextLine =
      !job.enabled || !job.cron
        ? 'Next run: —'
        : (function () {
            var d = nextRunDate(job.cron);
            return d ? 'Next run: ' + formatStamp(d) : 'Next run: —';
          })();
    return (
      '<div class="b-sheet">' +
      '<div class="job-details__head b-sheet__head">' +
      '<div class="job-details__heading">' +
      '<div class="job-details__eyebrow">' +
      icon(job.category === 'scans' ? 'library' : job.category === 'maintenance' ? 'briefcase' : 'sliders', 12) +
      '<span>' +
      esc(cat.label) +
      '</span>' +
      '<span aria-hidden="true">·</span>' +
      '<code>' +
      esc(job.id) +
      '</code>' +
      '</div>' +
      '<h2 class="job-details__title" id="b-sheet-title-' +
      job.id +
      '">' +
      esc(job.name) +
      '</h2>' +
      '</div>' +
      '<button type="button" class="btn btn-ghost btn-icon btn-sm" data-action="close-sheet" data-focus-key="sheet-close" aria-label="Close job details">' +
      icon('x', 16) +
      '</button>' +
      '</div>' +
      '<div class="job-sheet__scroll">' +
      '<div class="job-details__body b-sheet__body">' +
      '<p class="job-details__desc">' +
      esc(job.description) +
      '</p>' +
      '<section class="b-section" aria-label="' +
      (job.running ? 'Running now' : 'Last run') +
      '">' +
      '<div class="b-section__label">' +
      (job.running ? 'Running now' : 'Last run') +
      '</div>' +
      renderBLastBlock(job) +
      '</section>' +
      '<div class="b-sheet__action">' +
      renderBRunButton(job, 'b-sheet-run-' + job.id) +
      '</div>' +
      '<div class="details-rule"></div>' +
      '<section class="b-section" aria-label="Schedule">' +
      '<div class="switch-row">' +
      '<span class="switch-label" id="b-switch-label-' +
      job.id +
      '">Automatic schedule</span>' +
      '<button type="button" class="switch" role="switch" aria-checked="' +
      job.enabled +
      '" aria-labelledby="b-switch-label-' +
      job.id +
      '" data-action="toggle-schedule" data-job="' +
      job.id +
      '" data-focus-key="switch-' +
      job.id +
      '"></button>' +
      '</div>' +
      '<form class="cron-form" data-cron-form data-job="' +
      job.id +
      '" novalidate>' +
      '<label class="field-label" for="b-cron-' +
      job.id +
      '">Cron schedule</label>' +
      '<div class="cron-row">' +
      '<input class="input" id="b-cron-' +
      job.id +
      '" name="cron" type="text" inputmode="text" autocomplete="off" spellcheck="false" value="' +
      esc(draft) +
      '" placeholder="0 4 * * *" aria-describedby="b-cron-hint-' +
      job.id +
      '"' +
      (invalid ? ' aria-invalid="true"' : '') +
      ' data-cron-input data-job="' +
      job.id +
      '">' +
      '<button type="submit" class="btn btn-outline btn-sm" data-focus-key="cron-save-' +
      job.id +
      '"' +
      (saving ? ' disabled' : '') +
      '>' +
      (saving ? 'Saving…' : 'Save') +
      '</button>' +
      '</div>' +
      '<div class="field-hint" id="b-cron-hint-' +
      job.id +
      '">5 fields · empty clears the schedule.</div>' +
      feedbackHtml +
      '</form>' +
      '<p class="b-next-run">' +
      esc(nextLine) +
      '</p>' +
      '</section>' +
      '<div class="details-rule"></div>' +
      '<section class="b-section" aria-label="History">' +
      '<div class="history-head">' +
      '<span class="b-section__label">History</span>' +
      '<div class="history-head__right">' +
      (historyCount
        ? '<span class="history-count">' + esc(historyCount) + '</span>'
        : '') +
      '<button type="button" class="btn btn-ghost btn-sm" data-action="toggle-history" data-job="' +
      job.id +
      '" data-focus-key="history-' +
      job.id +
      '" aria-expanded="' +
      histOpen +
      '" aria-controls="b-history-' +
      job.id +
      '">' +
      icon('history', 14) +
      ' ' +
      (histOpen ? 'Hide history' : 'Show history') +
      '</button>' +
      '</div>' +
      '</div>' +
      '<div id="b-history-' +
      job.id +
      '">' +
      (histOpen ? renderBHistoryBody(job) : '') +
      '</div>' +
      '</section>' +
      '</div>' +
      '</div>' +
      '<div class="b-sheet__foot">' +
      renderBRunButton(job, 'b-sheet-run-foot-' + job.id) +
      '</div>' +
      '</div>'
    );
  }

  function renderB(opts) {
    opts = opts || {};
    var body = document.getElementById('screen-body');
    if (!body) return;
    updateFreshness();
    updatePreviewControls();
    if (isScreenState(state.screenState)) {
      body.innerHTML = renderScreenState();
      restoreFocus(opts.focusKey);
      return;
    }
    var running = runningJob();
    var jobs = filteredJobs();
    var rest = jobs.filter(function (job) {
      return !job.running;
    });
    var runningMatches =
      Boolean(running) &&
      (state.filter === 'all' || running.category === state.filter);
    var emptyTitle = runningMatches
      ? 'No other jobs in this category'
      : 'No jobs in this category';
    var emptyDesc = runningMatches
      ? 'The running job is shown above.'
      : 'Try another category filter.';
    body.innerHTML =
      renderBanner(running) +
      renderBFilter() +
      (rest.length
        ? '<div class="cards-grid">' + rest.map(renderBCard).join('') + '</div>'
        : '<div class="screen-state state-panel board-empty" role="status"><div class="state-panel__title">' +
          emptyTitle +
          '</div><p class="state-panel__desc">' +
          emptyDesc +
          '</p></div>');

    var dialog = document.getElementById('b-details-dialog');
    if (dialog && dialog.open && state.selectedId) {
      var prevScroll = 0;
      var prevScrollEl = dialog.querySelector('.job-sheet__scroll');
      if (prevScrollEl) prevScroll = prevScrollEl.scrollTop;
      dialog.innerHTML = renderBDetails(getJob(state.selectedId));
      dialog.setAttribute('aria-labelledby', 'b-sheet-title-' + state.selectedId);
      var nextScrollEl = dialog.querySelector('.job-sheet__scroll');
      if (nextScrollEl && prevScroll) nextScrollEl.scrollTop = prevScroll;
      ensureHistoryLoaded(state.selectedId);
    }
    restoreFocus(opts.focusKey);
  }

  /* ---------------------------------------------------------------------- */
  /* Dialogs                                                                */
  /* ---------------------------------------------------------------------- */

  function openDetailsSheet(jobId, openerKey) {
    var job = getJob(jobId);
    if (!job) return;
    var dialog = document.getElementById('b-details-dialog');
    if (!dialog) return;
    if (dialog.open && state.selectedId === jobId) {
      dialog.setAttribute('aria-labelledby', 'b-sheet-title-' + job.id);
      ensureHistoryLoaded(jobId);
      return;
    }
    state.suppressBDialogClose = false;
    if (openerKey) state.bSheetOpenerKey = openerKey;
    else if (!state.bSheetOpenerKey) state.bSheetOpenerKey = 'b-open-' + jobId;
    state.selectedId = jobId;
    state.sheetOpen = true;
    var prevScroll = 0;
    var prevScrollEl = dialog.querySelector('.job-sheet__scroll');
    if (dialog.open && prevScrollEl) prevScroll = prevScrollEl.scrollTop;
    dialog.innerHTML = renderBDetails(job);
    dialog.setAttribute('aria-labelledby', 'b-sheet-title-' + job.id);
    if (!dialog.open) dialog.showModal();
    var nextScrollEl = dialog.querySelector('.job-sheet__scroll');
    if (nextScrollEl && prevScroll) nextScrollEl.scrollTop = prevScroll;
    ensureHistoryLoaded(jobId);
  }

  function openMobileInspector(jobId) {
    var job = getJob(jobId);
    var dialog = document.getElementById('a-inspector-dialog');
    if (!job || !dialog) return;
    state.suppressADialogClose = false;
    state.selectedId = jobId;
    state.dialogJobId = jobId;
    state.dialogOpenerId = jobId;
    renderA();
    dialog.innerHTML =
      '<div class="job-sheet__scroll">' +
      renderJobDetails(job, 'a-sheet', 'close-inspector-sheet') +
      '</div>';
    dialog.setAttribute('aria-labelledby', 'a-sheet-title-' + job.id);
    if (!dialog.open) dialog.showModal();
    ensureHistoryLoaded(jobId);
  }

  function openRunDialog(jobId) {
    var job = getJob(jobId);
    var dialog = document.getElementById('run-dialog');
    var active = document.activeElement;
    state.runOpenerKey =
      active && typeof active.getAttribute === 'function'
        ? active.getAttribute('data-focus-key')
        : null;
    if (!job || !dialog) return;
    state.confirmJobId = jobId;
    var duration = fmtDuration(job.lastDurationMs);
    var titleId = 'run-dialog-title';
    dialog.innerHTML =
      '<div class="modal__body">' +
      '<div class="modal__head">' +
      '<span class="modal__icon">' +
      icon('play', 17) +
      '</span>' +
      '<div class="modal__heading">' +
      '<h2 class="modal__title" id="' +
      titleId +
      '">Run ' +
      esc(job.name) +
      ' now?</h2>' +
      '<p class="modal__desc">' +
      (duration
        ? 'It runs on the server and takes a while — the last run took <strong>' +
          esc(duration) +
          '</strong>. Only one run at a time: anything else waits in line.'
        : 'It runs on the server and takes a while. Only one run at a time: anything else waits in line.') +
      '</p>' +
      '</div>' +
      '<button type="button" class="btn btn-ghost btn-icon btn-sm" data-action="close-run-dialog" aria-label="Close confirmation">' +
      icon('x', 16) +
      '</button>' +
      '</div>' +
      (job.lastRunAt
        ? '<div class="modal__meta">' +
          '<span>Last run: <strong>' +
          esc(formatStamp(job.lastRunAt)) +
          '</strong></span>' +
          (duration
            ? '<span>Duration: <strong>' + esc(duration) + '</strong></span>'
            : '') +
          '<span>Result: <strong>' +
          (job.lastStatus === 'success'
            ? 'Succeeded'
            : job.lastStatus === 'error'
              ? 'Failed'
              : '—') +
          '</strong></span>' +
          '</div>'
        : '') +
      '<div class="modal__actions">' +
      '<button type="button" class="btn btn-outline" data-action="close-run-dialog">Cancel</button>' +
      '<button type="button" class="btn btn-primary" data-action="confirm-run">' +
      icon('play', 15) +
      ' Run now</button>' +
      '</div>' +
      '</div>';
    dialog.setAttribute('aria-labelledby', titleId);
    if (!dialog.open) dialog.showModal();
    var cancel = dialog.querySelector('[data-action="close-run-dialog"]');
    if (cancel) cancel.focus();
  }

  function focusKeyAfterRun(jobId) {
    var aDialog = document.getElementById('a-inspector-dialog');
    var bDialog = document.getElementById('b-details-dialog');
    if ((aDialog && aDialog.open) || (bDialog && bDialog.open)) {
      return 'sheet-close';
    }
    if (state.runOpenerKey) return state.runOpenerKey;
    if (currentVariant() === 'a') return 'row-' + jobId;
    return 'b-open-' + jobId;
  }

  function confirmRun() {
    var dialog = document.getElementById('run-dialog');
    var jobId = state.confirmJobId;
    var job = jobId ? getJob(jobId) : null;
    if (!job) {
      if (dialog && dialog.open) dialog.close();
      return;
    }
    var focusKey = focusKeyAfterRun(jobId);
    state.runOpenerKey = null;
    job.queued = true;
    state.confirmJobId = null;
    state.pendingRunFocusKey = focusKey;
    if (dialog && dialog.open) dialog.close();
    renderVariant({ focusKey: focusKey });
    var running = runningJob();
    if (running && running.id !== job.id) {
      toast(job.name + ' queued behind ' + running.name + '.', 'clock');
    } else {
      toast(job.name + ' queued to run now.', 'clock');
    }
  }

  /* ---------------------------------------------------------------------- */
  /* Shared UI helpers                                                      */
  /* ---------------------------------------------------------------------- */

  function updateFreshness() {
    var el = document.getElementById('freshness');
    if (!el) return;
    var ready = !isScreenState(state.screenState);
    el.hidden = !ready;
    if (ready) {
      el.innerHTML =
        '<span class="live-dot" aria-hidden="true"></span>' +
        esc(state.freshnessLabel);
    }
  }

  function updatePreviewControls() {
    var buttons = document.querySelectorAll('[data-preview-state]');
    for (var i = 0; i < buttons.length; i += 1) {
      buttons[i].setAttribute(
        'aria-pressed',
        String(buttons[i].getAttribute('data-preview-state') === state.screenState),
      );
    }
  }

  function restoreFocus(focusKey) {
    if (!focusKey) return;
    var scope = document.querySelector('dialog[open]') || document;
    var el = scope.querySelector(
      '[data-focus-key="' + String(focusKey).replace(/"/g, '\\"') + '"]',
    );
    if (el && typeof el.focus === 'function') {
      try {
        el.focus({ preventScroll: true });
      } catch (err) {
        el.focus();
      }
    }
  }

  var toastTimer = null;
  function toast(message, iconName) {
    var region = document.getElementById('toast-region');
    if (!region) return;
    region.innerHTML =
      '<div class="toast">' +
      icon(iconName || 'check', 14) +
      '<span>' +
      esc(message) +
      '</span></div>';
    window.clearTimeout(toastTimer);
    toastTimer = window.setTimeout(function () {
      region.innerHTML = '';
    }, 3600);
  }

  function currentVariant() {
    return document.body.getAttribute('data-variant');
  }

  function renderVariant(opts) {
    var variant = currentVariant();
    if (variant === 'a') renderA(opts);
    else if (variant === 'b') renderB(opts);
  }

  function normalizePreviewState(value) {
    var raw = String(value == null ? '' : value).trim().toLowerCase();
    if (raw === 'never-ran' || raw === 'empty-history') return 'history-empty';
    if (
      raw === 'history-error' ||
      raw === 'history-empty' ||
      raw === 'loading' ||
      raw === 'error' ||
      raw === 'empty' ||
      raw === 'ready'
    ) {
      return raw;
    }
    return 'ready';
  }

  function closeJobDialogsForScreenState() {
    var aDialog = document.getElementById('a-inspector-dialog');
    var bDialog = document.getElementById('b-details-dialog');
    var runDialog = document.getElementById('run-dialog');
    if (aDialog && aDialog.open) {
      state.suppressADialogClose = true;
      aDialog.close();
    }
    if (bDialog && bDialog.open) {
      state.suppressBDialogClose = true;
      bDialog.close();
    }
    if (runDialog && runDialog.open) {
      state.pendingRunFocusKey = null;
      runDialog.close();
    }
  }

  function setScreenState(next) {
    next = normalizePreviewState(next || 'ready');
    var variant = currentVariant();
    if (next === 'history-error' || next === 'history-empty') {
      var target = next === 'history-error' ? 'artwork_sweep' : 'backup_vacuum';
      var runDialog = document.getElementById('run-dialog');
      if (runDialog && runDialog.open) {
        state.pendingRunFocusKey = null;
        runDialog.close();
      }
      state.screenState = next;
      state.selectedId = target;
      state.dialogJobId = null;
      state.historyOpen[target] = true;
      delete state.historyLoaded[target];
      state.historyLoading[target] = false;
      if (next === 'history-error') state.historyError[target] = true;
      else delete state.historyError[target];
      if (variant === 'a') {
        if (window.matchMedia('(max-width: 1023px)').matches) {
          openMobileInspector(target);
        } else {
          renderA();
        }
      } else if (variant === 'b') {
        renderB();
        openDetailsSheet(target);
      }
      return;
    }
    closeJobDialogsForScreenState();
    state.screenState = next;
    state.historyError = {};
    state.selectedId = null;
    state.dialogJobId = null;
    state.dialogOpenerId = null;
    state.sheetOpen = false;
    state.pendingRunFocusKey = null;
    if (next === 'ready') {
      if (variant === 'a' && window.matchMedia('(min-width: 1024px)').matches) {
        state.selectedId = 'saude_biblioteca';
      }
    }
    renderVariant();
  }

  function validateCron(value) {
    var trimmed = String(value || '').trim();
    if (!trimmed) return { valid: true, empty: true };
    var parsed = parseCronDetailed(trimmed);
    if (!parsed.valid) {
      return { valid: false, message: parsed.message };
    }
    return { valid: true, empty: false, value: trimmed };
  }

  function handleCronSubmit(form) {
    var jobId = form.getAttribute('data-job');
    var job = getJob(jobId);
    if (!job) return;
    var input = form.querySelector('[data-cron-input]');
    var value = input ? input.value : '';
    var check = validateCron(value);
    if (!check.valid) {
      state.cronFeedback[jobId] = { type: 'error', message: check.message };
      renderVariant();
      var scope = document.querySelector('dialog[open]') || document;
      var el = scope.querySelector('[data-cron-input][data-job="' + jobId + '"]');
      if (el) {
        el.focus({ preventScroll: true });
        el.setAttribute('aria-invalid', 'true');
      }
      return;
    }
    state.cronFeedback[jobId] = { type: 'saving' };
    renderVariant({ focusKey: 'cron-save-' + jobId });
    window.setTimeout(function () {
      var current = getJob(jobId);
      if (!current) return;
      if (check.empty) {
        // Backend PATCH semantics: schedule_cron=null clears only the cron; the
        // enabled flag keeps whatever value it already had.
        current.cron = null;
        delete state.cronDrafts[jobId];
        state.cronFeedback[jobId] = {
          type: 'success',
          message: 'Schedule cleared — no automatic runs until a cron is saved.',
        };
      } else {
        current.cron = check.value;
        delete state.cronDrafts[jobId];
        state.cronFeedback[jobId] = {
          type: 'success',
          message: 'Schedule saved.',
        };
      }
      if (state.historyOpen[jobId] === undefined) state.historyOpen[jobId] = true;
      renderVariant({ focusKey: 'cron-save-' + jobId });
    }, 280);
  }

  function handleToggleSchedule(jobId) {
    var job = getJob(jobId);
    if (!job) return;
    job.enabled = !job.enabled;
    if (job.enabled && !job.cron) {
      // Backend PATCH semantics: toggling enabled does NOT seed a cron; the job
      // stays enabled but has no next run until the owner saves a schedule.
      state.cronFeedback[jobId] = {
        type: 'success',
        message: 'Automatic schedule enabled — save a cron to schedule it.',
      };
    } else {
      state.cronFeedback[jobId] = null;
    }
    renderVariant({ focusKey: 'switch-' + jobId });
  }

  function handleToggleHistory(jobId) {
    state.historyOpen[jobId] = !isHistoryOpen(jobId);
    renderVariant({ focusKey: 'history-' + jobId });
  }

  function handleToggleMessage(button) {
    var targetId = button.getAttribute('data-target');
    var msgKey = button.getAttribute('data-msg-key');
    var target = targetId ? document.getElementById(targetId) : null;
    if (!target) return;
    var next = !target.classList.contains('is-expanded');
    target.classList.toggle('is-expanded', next);
    button.setAttribute('aria-expanded', String(next));
    var label = button.getAttribute('data-expand-label') || 'Show full message';
    button.textContent = next ? 'Show less' : label;
    if (msgKey) {
      if (next) state.expandedMessages.add(msgKey);
      else state.expandedMessages.delete(msgKey);
    }
  }

  /* ---------------------------------------------------------------------- */
  /* Event wiring                                                           */
  /* ---------------------------------------------------------------------- */

  function handleAction(actionEl, event) {
    var action = actionEl.getAttribute('data-action');
    var jobId = actionEl.getAttribute('data-job');
    if (state.screenState === 'history-error' || state.screenState === 'history-empty') {
      state.screenState = 'ready';
    }
    switch (action) {
      case 'select-job': {
        if (!jobId) return;
        if (window.matchMedia('(max-width: 1023px)').matches) {
          openMobileInspector(jobId);
        } else {
          state.selectedId = jobId;
          state.dialogJobId = null;
          renderA({ focusKey: 'row-' + jobId });
        }
        break;
      }
      case 'close-inspector': {
        var previous = state.selectedId;
        state.selectedId = null;
        state.dialogJobId = null;
        renderA({ focusKey: previous ? 'row-' + previous : null });
        break;
      }
      case 'close-inspector-sheet': {
        var aDialog = document.getElementById('a-inspector-dialog');
        if (aDialog && aDialog.open) aDialog.close();
        break;
      }
      case 'open-sheet': {
        if (jobId) {
          openDetailsSheet(
            jobId,
            actionEl.getAttribute('data-focus-key') || null,
          );
        }
        break;
      }
      case 'close-sheet': {
        var bDialog = document.getElementById('b-details-dialog');
        if (bDialog && bDialog.open) bDialog.close();
        break;
      }
      case 'toggle-schedule': {
        if (jobId) handleToggleSchedule(jobId);
        break;
      }
      case 'run-now': {
        if (jobId) openRunDialog(jobId);
        break;
      }
      case 'close-run-dialog': {
        var runDialog = document.getElementById('run-dialog');
        if (runDialog && runDialog.open) runDialog.close();
        break;
      }
      case 'confirm-run': {
        confirmRun();
        break;
      }
      case 'toggle-history': {
        if (jobId) handleToggleHistory(jobId);
        break;
      }
      case 'toggle-message': {
        handleToggleMessage(actionEl);
        break;
      }
      case 'retry-history': {
        if (jobId) retryHistory(jobId);
        break;
      }
      case 'retry-load': {
        state.screenState = 'ready';
        state.historyError = {};
        var focusKey = null;
        if (currentVariant() === 'a') {
          if (
            window.matchMedia('(min-width: 1024px)').matches &&
            !state.selectedId
          ) {
            state.selectedId = 'saude_biblioteca';
          }
          var rowId = state.selectedId || (JOBS[0] ? JOBS[0].id : null);
          focusKey = rowId ? 'row-' + rowId : null;
        } else {
          var firstCard = JOBS.filter(function (j) {
            return !j.running;
          })[0];
          if (firstCard) focusKey = 'b-open-' + firstCard.id;
        }
        renderVariant({ focusKey: focusKey });
        toast('Jobs reloaded.', 'refresh');
        break;
      }
      case 'filter-category': {
        var category = actionEl.getAttribute('data-category');
        if (!category) return;
        state.filter = category;
        renderB({ focusKey: 'filter-' + category });
        break;
      }
      case 'refresh-jobs': {
        state.freshnessLabel = 'Updated just now';
        renderVariant();
        toast('Jobs refreshed.', 'refresh');
        break;
      }
      case 'open-admin-nav': {
        var navDialog = document.getElementById('admin-nav-dialog');
        if (navDialog && !navDialog.open) {
          navDialog.showModal();
          actionEl.setAttribute('aria-expanded', 'true');
        }
        break;
      }
      case 'close-admin-nav': {
        var navDialog2 = document.getElementById('admin-nav-dialog');
        if (navDialog2 && navDialog2.open) navDialog2.close();
        break;
      }
      default:
        break;
    }
  }

  function clearDialog(dialog) {
    if (!dialog) return;
    dialog.innerHTML = '';
    dialog.removeAttribute('aria-labelledby');
  }

  function wireShared() {
    document.addEventListener('click', function (event) {
      var previewButton = event.target.closest('[data-preview-state]');
      if (previewButton) {
        event.preventDefault();
        setScreenState(previewButton.getAttribute('data-preview-state') || 'ready');
        return;
      }
      var placeholder = event.target.closest('[data-placeholder]');
      if (placeholder) {
        event.preventDefault();
        toast(
          placeholder.getAttribute('data-placeholder') ||
            'This mockup only covers the Jobs screen.',
          'info',
        );
        return;
      }
      var actionEl = event.target.closest('[data-action]');
      if (actionEl) {
        var isSubmit = actionEl.tagName === 'BUTTON' && actionEl.type === 'submit';
        if (!isSubmit) {
          handleAction(actionEl, event);
        }
      }
    });

    document.addEventListener('submit', function (event) {
      var form = event.target.closest('[data-cron-form]');
      if (!form) return;
      event.preventDefault();
      handleCronSubmit(form);
    });

    document.addEventListener('input', function (event) {
      var input = event.target.closest('[data-cron-input]');
      if (!input) return;
      var jobId = input.getAttribute('data-job');
      if (jobId) state.cronDrafts[jobId] = input.value;
    });

    var runDialog = document.getElementById('run-dialog');
    if (runDialog) {
      runDialog.addEventListener('click', function (event) {
        if (event.target === runDialog) runDialog.close();
      });
      runDialog.addEventListener('close', function () {
        if (runDialog.open) return;
        clearDialog(runDialog);
        state.confirmJobId = null;
        var pending = state.pendingRunFocusKey;
        state.pendingRunFocusKey = null;
        if (pending) {
          // Native dialog focus restoration can race the re-render; restore to
          // the chosen control explicitly after the close event settles.
          window.setTimeout(function () {
            restoreFocus(pending);
          }, 0);
        }
      });
    }
    var aDialog = document.getElementById('a-inspector-dialog');
    if (aDialog) {
      aDialog.addEventListener('click', function (event) {
        if (event.target === aDialog) aDialog.close();
      });
      aDialog.addEventListener('close', function () {
        if (aDialog.open) return;
        clearDialog(aDialog);
        if (state.suppressADialogClose) {
          state.suppressADialogClose = false;
          state.dialogJobId = null;
          state.dialogOpenerId = null;
          return;
        }
        var id = state.dialogOpenerId || state.selectedId;
        state.selectedId = null;
        state.dialogJobId = null;
        state.dialogOpenerId = null;
        if (currentVariant() === 'a') {
          renderA({ focusKey: id ? 'row-' + id : null });
        }
      });
    }
    var bDialog = document.getElementById('b-details-dialog');
    if (bDialog) {
      bDialog.addEventListener('click', function (event) {
        if (event.target === bDialog) bDialog.close();
      });
      bDialog.addEventListener('close', function () {
        if (bDialog.open) return;
        clearDialog(bDialog);
        if (state.suppressBDialogClose) {
          state.suppressBDialogClose = false;
          state.bSheetOpenerKey = null;
          return;
        }
        var id = state.selectedId;
        var opener = state.bSheetOpenerKey;
        state.selectedId = null;
        state.sheetOpen = false;
        state.bSheetOpenerKey = null;
        if (currentVariant() === 'b') {
          renderB({
            focusKey: opener || (id ? 'b-open-' + id : null),
          });
        }
      });
    }
    var navDialog = document.getElementById('admin-nav-dialog');
    if (navDialog) {
      navDialog.addEventListener('click', function (event) {
        if (event.target === navDialog) navDialog.close();
      });
      navDialog.addEventListener('close', function () {
        var trigger = document.getElementById('open-admin-nav');
        if (trigger) trigger.setAttribute('aria-expanded', 'false');
      });
    }
  }

  function readPreviewStateFromQuery() {
    try {
      var params = new URLSearchParams(window.location.search);
      return normalizePreviewState(params.get('state'));
    } catch (err) {
      return 'ready';
    }
  }

  function boot() {
    wireShared();
    var variant = currentVariant();
    state.screenState = readPreviewStateFromQuery();
    var previewJob =
      state.screenState === 'history-error'
        ? 'artwork_sweep'
        : state.screenState === 'history-empty'
          ? 'backup_vacuum'
          : null;
    if (variant === 'a') {
      var mq = window.matchMedia('(max-width: 1023px)');
      if (previewJob) {
        state.selectedId = previewJob;
        state.historyOpen[previewJob] = true;
        if (state.screenState === 'history-error') {
          state.historyError[previewJob] = true;
        } else {
          delete state.historyError[previewJob];
        }
        if (mq.matches) openMobileInspector(previewJob);
        else renderA();
      } else {
        state.selectedId = mq.matches ? null : 'saude_biblioteca';
        renderA();
      }
      var onChange = function () {
        var aDialog = document.getElementById('a-inspector-dialog');
        if (mq.matches) {
          if (!aDialog || !aDialog.open) {
            state.selectedId = null;
            state.dialogJobId = null;
            renderA();
          }
        } else {
          if (aDialog && aDialog.open) {
            // Closing the mobile sheet on resize is not a user dismissal:
            // keep the desktop selection and let the async close event skip
            // clearing it.
            state.suppressADialogClose = true;
            aDialog.close();
          }
          if (!state.selectedId) state.selectedId = 'saude_biblioteca';
          renderA();
        }
      };
      if (typeof mq.addEventListener === 'function') mq.addEventListener('change', onChange);
      else if (typeof mq.addListener === 'function') mq.addListener(onChange);
    } else if (variant === 'b') {
      renderB();
      if (previewJob) {
        state.selectedId = previewJob;
        state.historyOpen[previewJob] = true;
        delete state.historyLoaded[previewJob];
        if (state.screenState === 'history-error') {
          state.historyError[previewJob] = true;
        } else {
          delete state.historyError[previewJob];
        }
        openDetailsSheet(previewJob);
      }
    }
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }
})();
