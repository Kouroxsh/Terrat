import React, { useState } from 'react';
import { Check, Sun, Moon, Monitor } from 'lucide-react';
import { SectionHeader } from './SectionHeader';

interface ThemeInfo {
  id: string;
  name: string;
  tag: string;
  bg: string;
  fg: string;
  header: string;
  accent: string;
  mode: 'dark' | 'light';
  dots?: { close: string; min: string; max: string };
  colors?: string[];
}

export const ThemePreview: React.FC = () => {
  const themes: ThemeInfo[] = [
    {
      id: 'tokyo-night',
      name: 'Tokyo Night',
      tag: 'Default Dark',
      bg: '#1a1b26',
      fg: '#c0caf5',
      header: '#13141c',
      accent: '#7aa2f7',
      mode: 'dark',
      dots: { close: '#f7768e', min: '#e0af68', max: '#9ece6a' },
      colors: ['#f7768e', '#e0af68', '#9ece6a', '#7dcfff', '#7aa2f7', '#bb9af7'],
    },
    {
      id: 'catppuccin-mocha',
      name: 'Catppuccin Mocha',
      tag: 'Charcoal Dark',
      bg: '#1e1e2e',
      fg: '#cdd6f4',
      header: '#181825',
      accent: '#89b4fa',
      mode: 'dark',
      dots: { close: '#f38ba8', min: '#f9e2af', max: '#a6e3a1' },
      colors: ['#f38ba8', '#f9e2af', '#a6e3a1', '#94e2d5', '#89b4fa', '#f5c2e7'],
    },
    {
      id: 'minecraft',
      name: 'Minecraft',
      tag: '',
      bg: '#191c19',
      fg: '#e4e7dd',
      header: '#131513',
      accent: '#55ff55',
      mode: 'dark',
      dots: { close: '#ff4747', min: '#ffaa00', max: '#55ff55' },
      colors: ['#ff5555', '#ffff55', '#55ff55', '#55ffff', '#5a78ff', '#e37bfb'],
    },
    {
      id: 'tokyo-day',
      name: 'Tokyo Day',
      tag: 'Crisp Light',
      bg: '#f2f4f8',
      fg: '#343b58',
      header: '#e6e9ef',
      accent: '#2e7de9',
      mode: 'light',
      dots: { close: '#f52a65', min: '#8c6c3e', max: '#587539' },
      colors: ['#f52a65', '#8c6c3e', '#587539', '#007197', '#2e7de9', '#9854f1'],
    },
    {
      id: 'solarized-light',
      name: 'Solarized Light',
      tag: 'Parchment Light',
      bg: '#fdf6e3',
      fg: '#657b83',
      header: '#eee8d5',
      accent: '#268bd2',
      mode: 'light',
      dots: { close: '#dc322f', min: '#b58900', max: '#859900' },
      colors: ['#dc322f', '#b58900', '#859900', '#2aa198', '#268bd2', '#d33682'],
    },
  ];

  const [selectedTheme, setSelectedTheme] = useState<ThemeInfo>(themes[0]);

  return (
    <section id="themes" className="py-20 sm:py-24 hairline-b bg-tokyo-bg">
      <div className="max-w-7xl mx-auto px-4 sm:px-6">
        <div className="flex flex-col md:flex-row md:items-end justify-between gap-6 mb-12">
          <SectionHeader
            eyebrow="Color themes"
            title="Built-in color palettes"
          />
          <p className="font-mono text-xs text-[#a9b1d6] max-w-md md:text-right md:pb-1">
            Change the theme with <code className="text-tokyo-fg">Ctrl+,</code> or set it in <code className="text-tokyo-fg">config.json</code>.
          </p>
        </div>

        {/* Theme Selector & Live Preview Box */}
        <div className="grid grid-cols-1 lg:grid-cols-12 gap-8 items-start">
          {/* Theme List */}
          <div className="lg:col-span-5 flex flex-col gap-3 font-mono text-xs">
            <div className="text-[#a9b1d6] uppercase tracking-wider mb-1">
              Themes
            </div>

            {themes.map((th) => (
              <button
                key={th.id}
                onClick={() => setSelectedTheme(th)}
                aria-pressed={selectedTheme.id === th.id}
                className={`anim p-3.5 rounded-sm border text-left flex items-center justify-between ${
                  selectedTheme.id === th.id
                    ? 'bg-tokyo-bg border-tokyo-accent'
                    : 'bg-tokyo-surface border-tokyo-border hover:border-[#565f89]'
                }`}
              >
                <div className="flex items-center gap-3">
                  <div className="w-4 h-4 rounded-full border border-black/20 shrink-0" style={{ backgroundColor: th.bg }} aria-hidden="true" />
                  <div>
                    <div className="font-bold text-white text-sm">{th.name}</div>
                    {th.tag && <div className="text-xs text-[#a9b1d6]">{th.tag}</div>}
                  </div>
                </div>

                <div className="flex items-center gap-2">
                  {th.mode === 'dark' ? (
                    <Moon className="w-3.5 h-3.5 text-tokyo-accent" aria-hidden="true" />
                  ) : (
                    <Sun className="w-3.5 h-3.5 text-tokyo-yellow" aria-hidden="true" />
                  )}
                  {selectedTheme.id === th.id && <Check className="w-4 h-4 text-tokyo-green" aria-hidden="true" />}
                </div>
              </button>
            ))}

            {/* FreeDesktop portal note */}
            <div className="p-3.5 bg-tokyo-surface border border-tokyo-border rounded-sm flex items-start gap-3 text-xs text-[#a9b1d6]">
              <Monitor className="w-4 h-4 text-tokyo-accent shrink-0 mt-0.5" aria-hidden="true" />
              <div>
                <span className="font-bold text-white">Automatic theme:</span> Follows the desktop light or dark setting when it can be detected.
              </div>
            </div>
          </div>

          {/* Live Preview Window */}
          <div className="lg:col-span-7">
            <div
              key={selectedTheme.id}
              className={`fade-in rounded-sm overflow-hidden border shadow-2xl ${
                selectedTheme.id === 'minecraft'
                  ? 'border-2 border-black shadow-[inset_2px_2px_0_#4a4e4a,inset_-2px_-2px_0_#141614]'
                  : 'border-tokyo-border'
              }`}
              style={{ backgroundColor: selectedTheme.bg }}
            >
              {/* Header */}
              <div
                className="h-8 flex items-center justify-between px-3 border-b"
                style={{
                  backgroundColor: selectedTheme.header,
                  borderColor: selectedTheme.mode === 'dark' ? '#292e42' : '#d0d7de',
                }}
              >
                <div className="flex items-center gap-1.5">
                  {selectedTheme.id === 'minecraft' ? (
                    <>
                      <div
                        className="w-3 h-3 bg-[#b81818] border border-black shadow-[inset_1px_1px_0_#ff6666,inset_-1px_-1px_0_#660000]"
                        title="Redstone (Close)"
                      />
                      <div
                        className="w-3 h-3 bg-[#dca316] border border-black shadow-[inset_1px_1px_0_#ffea75,inset_-1px_-1px_0_#7a5700]"
                        title="Gold (Minimize)"
                      />
                      <div
                        className="w-3 h-3 bg-[#1db347] border border-black shadow-[inset_1px_1px_0_#70ff94,inset_-1px_-1px_0_#0c6922]"
                        title="Emerald (Maximize)"
                      />
                    </>
                  ) : (
                    <>
                      <div
                        className="w-2.5 h-2.5 rounded-full"
                        style={{ backgroundColor: selectedTheme.dots?.close || '#f7768e' }}
                      />
                      <div
                        className="w-2.5 h-2.5 rounded-full"
                        style={{ backgroundColor: selectedTheme.dots?.min || '#e0af68' }}
                      />
                      <div
                        className="w-2.5 h-2.5 rounded-full"
                        style={{ backgroundColor: selectedTheme.dots?.max || '#9ece6a' }}
                      />
                    </>
                  )}
                </div>
                <div
                  className={`font-mono text-xs ${selectedTheme.id === 'minecraft' ? '[text-shadow:1px_1px_0px_#153f15] font-bold' : ''}`}
                  style={{ color: selectedTheme.accent }}
                >
                  terrat &mdash; {selectedTheme.name}
                </div>
                <div className="font-mono text-xs opacity-50" style={{ color: selectedTheme.fg }}>
                  80x24
                </div>
              </div>

              {/* Terminal Preview Content */}
              <div
                className={`p-5 font-mono text-xs space-y-2 leading-relaxed ${
                  selectedTheme.id === 'minecraft' ? '[text-shadow:1px_1px_0px_#111111]' : ''
                }`}
                style={{ color: selectedTheme.fg }}
              >
                <div className="flex items-center gap-2">
                  <span style={{ color: selectedTheme.accent }} className="font-bold">terrat@terrat</span>
                  <span className="opacity-50">:</span>
                  <span style={{ color: selectedTheme.accent }}>~/terrat</span>
                  <span className="opacity-50">$</span>
                  <span>git status -s</span>
                  {selectedTheme.id === 'minecraft' && (
                    <span className="inline-block w-2 h-3.5 bg-[#55ffff] border border-black shadow-[inset_1px_1px_0_#aaffff,inset_-1px_-1px_0_#008888]" />
                  )}
                </div>

                <div className="pl-2 space-y-0.5 text-xs">
                  <div style={{ color: selectedTheme.colors ? selectedTheme.colors[2] : '#9ece6a' }}>&nbsp;M internal/render/font.go</div>
                  <div style={{ color: selectedTheme.colors ? selectedTheme.colors[2] : '#9ece6a' }}>&nbsp;M internal/terminal/terminal.go</div>
                  <div style={{ color: selectedTheme.colors ? selectedTheme.colors[2] : '#9ece6a' }}>&nbsp;M internal/app/modals.go</div>
                </div>

                <div className="flex items-center gap-2 pt-2">
                  <span style={{ color: selectedTheme.accent }} className="font-bold">terrat@terrat</span>
                  <span className="opacity-50">:</span>
                  <span style={{ color: selectedTheme.accent }}>~/terrat</span>
                  <span className="opacity-50">$</span>
                  <span>go test ./internal/terminal</span>
                </div>

                <div className="pl-2 space-y-0.5 text-xs">
                  <div>=== RUN   TestTabCreation</div>
                  <div style={{ color: selectedTheme.colors ? selectedTheme.colors[2] : '#9ece6a' }}>--- PASS: TestTabCreation (0.00s)</div>
                  <div>=== RUN   TestPTYAllocation</div>
                  <div style={{ color: selectedTheme.colors ? selectedTheme.colors[2] : '#9ece6a' }}>--- PASS: TestPTYAllocation (0.01s)</div>
                  <div>=== RUN   TestSearchBuffer</div>
                  <div style={{ color: selectedTheme.colors ? selectedTheme.colors[2] : '#9ece6a' }}>--- PASS: TestSearchBuffer (0.00s)</div>
                  <div style={{ color: selectedTheme.colors ? selectedTheme.colors[2] : '#9ece6a' }} className="font-bold">PASS</div>
                  <div className="opacity-75">ok&nbsp;&nbsp;github.com/Kouroxsh/Terrat/internal/terminal&nbsp;&nbsp;0.012s</div>
                </div>

                {/* ANSI color swatches */}
                <div className="pt-3 border-t border-black/10 flex gap-1">
                  {(selectedTheme.colors || ['#f7768e', '#e0af68', '#9ece6a', '#7dcfff', '#7aa2f7', '#bb9af7']).map((hex) => (
                    <div
                      key={hex}
                      className="w-6 h-3.5 rounded-sm"
                      style={{ backgroundColor: hex }}
                      title={hex}
                    />
                  ))}
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </section>
  );
};
