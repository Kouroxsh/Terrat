import React from 'react';
import { REPO, VERSION } from '../version';

const LINKS: [string, string][] = [
  ['Shortcuts', `${REPO}#keyboard-shortcuts`],
  ['Configuration', `${REPO}#configuration`],
  ['Benchmarks', `${REPO}#benchmarks`],
  ['Report a bug', `${REPO}/issues`],
];

export const Footer: React.FC = () => (
  <footer className="max-w-[1600px] mx-auto px-6 lg:px-12">
    <div className="border-t border-line py-10 flex flex-col sm:flex-row gap-6 sm:items-center justify-between text-sm">
      <div className="flex items-center gap-2.5 text-dim">
        <img src="./icon.png" alt="" className="w-5 h-5" />
        <span>terrat v{VERSION} · MIT license</span>
      </div>
      <nav className="flex flex-wrap gap-x-6 gap-y-2 text-faint">
        {LINKS.map(([label, href]) => (
          <a key={label} href={href} className="hover:text-paper transition-colors">
            {label}
          </a>
        ))}
      </nav>
    </div>
  </footer>
);
