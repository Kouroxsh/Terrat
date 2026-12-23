import React from 'react';

const Keys: React.FC<{ items: [string, string][] }> = ({ items }) => (
  <dl className="mt-7 grid grid-cols-[auto_1fr] gap-x-6 gap-y-2.5 text-sm">
    {items.map(([k, v]) => (
      <React.Fragment key={k}>
        <dt className="font-mono text-paper whitespace-nowrap">{k}</dt>
        <dd className="text-dim">{v}</dd>
      </React.Fragment>
    ))}
  </dl>
);

const Section: React.FC<{
  id?: string;
  title: string;
  body: React.ReactNode;
  keys?: [string, string][];
  aside: React.ReactNode;
}> = ({ id, title, body, keys, aside }) => (
  <section id={id} className="max-w-[1600px] mx-auto px-6 lg:px-12">
    <div className="border-t border-line py-14 sm:py-20 grid lg:grid-cols-2 gap-10 lg:gap-16 xl:gap-24 items-center [&>*]:min-w-0">
      <div className="max-w-lg xl:max-w-xl">
        <h2 className="text-3xl sm:text-4xl xl:text-5xl font-semibold tracking-[-0.03em] leading-tight">{title}</h2>
        <div className="mt-5 text-dim text-lg xl:text-xl leading-relaxed">{body}</div>
        {keys && <Keys items={keys} />}
      </div>
      <div>{aside}</div>
    </div>
  </section>
);

const FIXES: [string, string, string][] = [
  ['gti status', 'git status', 'command'],
  ['git puch', 'git push', 'subcommand'],
  ['echo "hello', 'echo "hello"', 'quote'],
  ['ls && && pwd', 'ls && pwd', 'separator'],
  ['apt install htop', 'sudo apt install htop', 'needs sudo'],
];

const TypoFixes = () => (
  <div className="rounded-xl border border-line bg-deep p-2 font-mono text-[13px] sm:text-sm xl:text-[15px]">
    {FIXES.map(([from, to, kind]) => (
      <div key={from} className="grid grid-cols-[1fr_auto] sm:grid-cols-[1fr_1fr_auto] gap-x-4 gap-y-1 px-4 py-3 rounded-lg odd:bg-ink/60">
        <span className="text-faint line-through decoration-faint/60">{from}</span>
        <span className="text-paper order-3 sm:order-none col-span-2 sm:col-span-1">{to}</span>
        <span className="text-faint text-xs self-center text-right">{kind}</span>
      </div>
    ))}
  </div>
);

const Pane: React.FC<{ title: string; lines: string[]; focused?: boolean; className?: string }> = ({
  title,
  lines,
  focused,
  className = '',
}) => (
  <div className={`rounded-md border p-3 font-mono text-[11px] sm:text-xs xl:text-[13px] leading-5 xl:leading-6 overflow-hidden ${focused ? 'border-paper' : 'border-line'} ${className}`}>
    <div className={focused ? 'text-paper' : 'text-faint'}>{title}</div>
    {lines.map((l, i) => (
      <div key={i} className="text-dim whitespace-pre truncate">{l}</div>
    ))}
  </div>
);

const Panes = () => (
  <div className="rounded-xl border border-line bg-deep overflow-hidden">
    <div className="flex h-10 border-b border-line font-mono text-xs">
      <span className="px-4 flex items-center border-r border-line text-paper">1: nvim</span>
      <span className="px-4 flex items-center border-r border-line text-faint">2: htop</span>
      <span className="px-4 flex items-center text-faint">+</span>
    </div>
    <div className="grid grid-cols-2 grid-rows-2 gap-2 p-2 h-[280px] xl:h-[340px]">
      <Pane
        className="row-span-2"
        focused
        title="nvim layout.go"
        lines={[
          'func (t *Tab) split(dir SplitDir, newPane *Pane) bool {',
          '    leaf := t.leafOf(t.focused)',
          '    if leaf == nil {',
          '        return false',
          '    }',
          '    old := &node{pane: leaf.pane, parent: leaf}',
          '    added := &node{pane: newPane, parent: leaf}',
        ]}
      />
      <Pane title="bash" lines={['$ go test ./internal/app', 'ok  .../internal/app', '$']} />
      <Pane title="bash" lines={['$ git log --oneline -2', '43d2ca7 Release 3.1.0', 'f82941f Replace the app icon', '$']} />
    </div>
  </div>
);

const MORE: [string, string][] = [
  ['Rewind', 'Enable in Preferences, then press Ctrl+Shift+R to search and compare recent text screens. Visible secrets can be captured. Ctrl+Shift+Delete turns it off and clears this window’s Rewind history.'],
  ['SSH labels', 'See the requested host on direct SSH connections. Terrat can ask before pasting multiple lines on hosts marked as production.'],
  ['Restore your layout', 'Optionally reopen tabs, splits and local folders with fresh shells. Commands and connections stay closed.'],
  ['Search the scrollback', 'Ctrl+Shift+F searches all of it, not just the screen. Enter and Shift+Enter jump between matches.'],
  ['Safe paste', 'Paste is bracketed, and escape sequences and bidi override characters are stripped before they reach the shell.'],
  ['Seven themes', 'Terrat and Terrat Light, which follow the desktop by default, plus Tokyo Night, Catppuccin Mocha, Minecraft, Tokyo Day and Solarized Light.'],
  ['Persian and Arabic', 'Letters are joined and shaped with a bundled font, and wide characters take two cells so the cursor stays put.'],
  ['Clickable links', 'Hold Ctrl over a URL and click to open it in your default browser.'],
  ['International keyboards', 'Dead keys and AltGr work: on us-intl, ´ then e gives é and AltGr+5 gives €.'],
];

const More = () => (
  <section className="max-w-[1600px] mx-auto px-6 lg:px-12">
    <div className="border-t border-line py-14 sm:py-20">
      <h2 className="text-3xl sm:text-4xl xl:text-5xl font-semibold tracking-[-0.03em]">And the everyday things, done carefully.</h2>
      <div className="mt-10 grid sm:grid-cols-2 lg:grid-cols-3 gap-x-10 gap-y-8">
        {MORE.map(([title, text]) => (
          <div key={title} className="border-t border-line pt-5">
            <h3 className="font-medium text-paper xl:text-lg">{title}</h3>
            <p className="mt-2 text-dim xl:text-lg leading-relaxed">{text}</p>
          </div>
        ))}
      </div>
    </div>
  </section>
);

export const Sections: React.FC = () => (
  <div id="features">
    <Section
      title="Typos get fixed before they run."
      body={
        <>
          <p>
            Terrat checks the command line as you type: command names, subcommands, quotes and separators. It flags a
            command that probably wants sudo. File paths are left alone.
          </p>
          <p className="mt-4">
            Suggestions also come from your own Bash or Zsh history, and paths with spaces, quotes and{' '}
            <span className="font-mono text-paper">~</span> complete correctly.
          </p>
        </>
      }
      keys={[
        ['Alt+Enter', 'Apply the fix'],
        ['Tab', 'Accept a history or path suggestion'],
        ['Ctrl+Shift+D', 'Turn checking off'],
      ]}
      aside={<TypoFixes />}
    />
    <Section
      title="Tabs and split panes."
      body={
        <p>
          Every tab and pane is its own shell, and the tab title shows what is running. A new pane starts in the same
          directory. Each pane keeps its own scrollback, and the focused one is framed.
        </p>
      }
      keys={[
        ['Ctrl+Shift+E', 'Split side by side'],
        ['Ctrl+Shift+O', 'Split top and bottom'],
        ['Ctrl+Shift+Arrow', 'Move between panes'],
        ['Ctrl+Shift+T', 'New tab'],
      ]}
      aside={<Panes />}
    />
    <More />
  </div>
);
