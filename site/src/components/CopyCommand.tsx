import React, { useState } from 'react';

export const CopyCommand: React.FC<{ command: string; className?: string }> = ({ command, className = '' }) => {
  const [copied, setCopied] = useState(false);
  const copy = () => {
    navigator.clipboard.writeText(command).then(() => {
      setCopied(true);
      setTimeout(() => setCopied(false), 1600);
    });
  };
  return (
    <div className={`flex items-center gap-3 rounded-lg border border-line bg-deep pl-4 pr-1 py-1.5 font-mono text-[13px] ${className}`}>
            <code className="flex-1 min-w-0 overflow-x-auto no-scrollbar whitespace-nowrap text-paper">{command}</code>
      <button
        onClick={copy}
        className="shrink-0 rounded-md px-2.5 py-1.5 text-xs text-dim hover:text-paper hover:bg-line transition-colors"
        aria-label={`Copy: ${command}`}
      >
        {copied ? 'Copied' : 'Copy'}
      </button>
    </div>
  );
};
