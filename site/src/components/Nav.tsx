import React from 'react';
import { GithubIcon } from './GithubIcon';
import { REPO } from '../version';

export const Nav: React.FC = () => (
  <header className="max-w-[1600px] mx-auto px-6 lg:px-12 h-20 flex items-center justify-between">
    <a href="#" className="flex items-center gap-2.5">
      <img src="./icon.png" alt="" className="w-7 h-7" />
      <span className="font-semibold tracking-tight text-lg">terrat</span>
    </a>
    <nav className="flex items-center gap-7 text-sm text-dim">
      <a href="#features" className="hidden sm:inline hover:text-paper transition-colors">Features</a>
      <a href="#install" className="hidden sm:inline hover:text-paper transition-colors">Install</a>
      <a href={REPO} className="flex items-center gap-2 hover:text-paper transition-colors">
        <GithubIcon className="w-4 h-4" />
        GitHub
      </a>
    </nav>
  </header>
);
