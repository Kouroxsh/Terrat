import React from 'react';
import { TerminalDemo } from './TerminalDemo';
import { CopyCommand } from './CopyCommand';
import { RELEASE, VERSION } from '../version';

export const Hero: React.FC = () => (
  <section className="max-w-[1600px] mx-auto px-6 lg:px-12 pt-6 sm:pt-12 xl:pt-20 pb-16 sm:pb-20 xl:pb-28">
    <div className="grid lg:grid-cols-2 2xl:grid-cols-[1fr_1.15fr] gap-12 lg:gap-14 2xl:gap-20 items-center [&>*]:min-w-0">
      <div>
        <h1 className="text-[2.6rem] leading-[1.05] sm:text-6xl xl:text-7xl font-semibold tracking-[-0.035em]">
          The terminal that catches your typos before you hit Enter.
        </h1>
        <p className="mt-6 text-lg xl:text-xl text-dim max-w-md xl:max-w-lg leading-relaxed">
          A small, fast terminal for Linux. One Go binary, with tabs, split panes and scrollback search.
        </p>
        <CopyCommand className="mt-10 max-w-lg" command="go install github.com/Kouroxsh/Terrat/cmd/terrat@latest" />
        <p className="mt-4 text-sm text-faint">
          Or get a <a href="#install" className="text-dim underline underline-offset-4 decoration-line hover:text-paper">.deb, .rpm or Arch package</a>
          {' · '}
          <a href={RELEASE} className="text-dim hover:text-paper">v{VERSION}</a>
        </p>
      </div>
      <TerminalDemo />
    </div>
  </section>
);
