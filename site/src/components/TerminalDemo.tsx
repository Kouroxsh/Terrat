import React, { useEffect, useState } from 'react';

type Row = { kind: 'cmd'; text: string } | { kind: 'out'; text: string };

type State = {
  rows: Row[];
  input: string;
  ghost: string;
  hint: { from: string; to: string } | null;
  fixed: string | null;
  key: string | null;
};

// Earlier commands already on screen, so the demo never starts from a blank window.
const PRELUDE: Row[] = [
  { kind: 'cmd', text: 'cd ~/terrat' },
  { kind: 'cmd', text: 'ls' },
  { kind: 'out', text: 'LICENSE  Makefile  README.md  VERSION  assets  cmd' },
  { kind: 'out', text: 'go.mod   go.sum    internal   packaging  site' },
];

const EMPTY: State = { rows: PRELUDE, input: '', ghost: '', hint: null, fixed: null, key: null };

const GIT_STATUS = [
  'On branch main',
  "Your branch is up to date with 'origin/main'.",
  '',
  'Changes not staged for commit:',
  '        modified:   internal/app/panes.go',
];

// The finished state, shown as-is when the visitor prefers reduced motion.
const FINAL: State = {
  rows: [
    ...PRELUDE,
    { kind: 'cmd', text: 'git status' },
    ...GIT_STATUS.map((text) => ({ kind: 'out' as const, text })),
  ],
  input: 'git pu',
  ghost: 'sh origin main',
  hint: null,
  fixed: null,
  key: null,
};

const Prompt: React.FC = () => (
  <span className="text-dim">
    ~/terrat <span className="text-faint">$</span>{' '}
  </span>
);

export const TerminalDemo: React.FC = () => {
  const [s, setS] = useState<State>(EMPTY);

  useEffect(() => {
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      setS(FINAL);
      return;
    }
    let alive = true;
    const sleep = (ms: number) =>
      new Promise<void>((resolve, reject) =>
        setTimeout(() => (alive ? resolve() : reject(new Error('stopped'))), ms),
      );
    const patch = (p: Partial<State>) => alive && setS((prev) => ({ ...prev, ...p }));
    const type = async (base: string, text: string) => {
      for (let i = 1; i <= text.length; i++) {
        patch({ input: base + text.slice(0, i) });
        await sleep(60 + Math.random() * 60);
      }
    };
    const press = async (key: string, hold = 650) => {
      patch({ key });
      await sleep(hold);
      patch({ key: null });
    };

    const run = async () => {
      while (alive) {
        setS(EMPTY);
        await sleep(700);
        await type('', 'gti');
        await sleep(120);
        patch({ hint: { from: 'gti', to: 'git' } });
        await type('gti', ' status');
        await sleep(1300);
        patch({ key: 'Alt+Enter', input: 'git status', hint: null, fixed: 'git' });
        await sleep(650);
        patch({ key: null });
        await sleep(700);
        await press('Enter', 350);
        setS((prev) => ({
          ...prev,
          rows: [...prev.rows, { kind: 'cmd', text: prev.input }, ...GIT_STATUS.map((text) => ({ kind: 'out' as const, text }))],
          input: '',
          fixed: null,
        }));
        await sleep(1000);
        await type('', 'git pu');
        patch({ ghost: 'sh origin main' });
        await sleep(1500);
        patch({ key: 'Tab', input: 'git push origin main', ghost: '' });
        await sleep(650);
        patch({ key: null });
        await sleep(600);
        await press('Enter', 350);
        setS((prev) => ({
          ...prev,
          rows: [...prev.rows, { kind: 'cmd', text: prev.input }, { kind: 'out', text: 'Everything up-to-date' }],
          input: '',
        }));
        await sleep(3200);
      }
    };
    run().catch(() => {});
    return () => {
      alive = false;
    };
  }, []);

  const fixedRest = s.fixed && s.input.startsWith(s.fixed) ? s.input.slice(s.fixed.length) : null;

  return (
    <div className="rounded-xl border border-line bg-deep overflow-hidden" aria-hidden="true">
      <div className="flex items-center justify-between h-10 px-4 border-b border-line font-mono text-xs text-faint">
        <span className="text-dim">1: bash</span>
        <span
          className={`px-2 py-0.5 rounded border transition-opacity duration-150 ${
            s.key ? 'opacity-100 border-paper text-paper' : 'opacity-0 border-transparent'
          }`}
        >
          {s.key ?? 'Enter'}
        </span>
      </div>
      <div className="p-5 font-mono text-[13px] sm:text-sm xl:text-[15px] leading-6 xl:leading-7 h-[264px] xl:h-[340px] overflow-hidden flex flex-col justify-end">
        {s.rows.map((r, i) =>
          r.kind === 'cmd' ? (
            <div key={i} className="whitespace-pre">
              <Prompt />
              <span className="text-paper">{r.text}</span>
            </div>
          ) : (
            <div key={i} className="whitespace-pre text-dim min-h-6">
              {r.text}
            </div>
          ),
        )}
        <div className="whitespace-pre">
          <Prompt />
          {fixedRest !== null ? (
            <>
              <span className="text-ink bg-signal">{s.fixed}</span>
              <span className="text-paper">{fixedRest}</span>
            </>
          ) : (
            <span className="text-paper">{s.input}</span>
          )}
          <span className="caret inline-block w-[0.6em] h-[1.1em] -mb-[0.2em] bg-paper" />
          <span className="text-faint">{s.ghost}</span>
        </div>
        <div className={`whitespace-pre h-6 ${s.hint ? 'opacity-100' : 'opacity-0'}`}>
          {s.hint && (
            <>
              <span className="text-dim">  did you mean </span>
              <span className="text-signal">{s.hint.to}</span>
              <span className="text-dim">?  </span>
              <span className="text-faint">Alt+Enter to fix</span>
            </>
          )}
        </div>
      </div>
    </div>
  );
};
