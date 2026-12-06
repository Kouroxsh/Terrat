import React from 'react';
import { CopyCommand } from './CopyCommand';
import { RELEASE, VERSION } from '../version';

const PACKAGES: [string, string][] = [
  ['Debian, Ubuntu', `sudo apt install ./terrat_${VERSION}_amd64.deb`],
  ['Fedora, openSUSE', `sudo dnf install ./terrat-${VERSION}-1.x86_64.rpm`],
  ['Arch Linux', `sudo pacman -U ./terrat-${VERSION}-1-x86_64.pkg.tar.zst`],
  ['From source', 'git clone https://github.com/Kouroxsh/Terrat.git && cd Terrat && make install'],
];

export const Install: React.FC = () => (
  <section id="install" className="max-w-[1600px] mx-auto px-6 lg:px-12">
    <div className="border-t border-line py-14 sm:py-20">
      <div className="flex flex-wrap items-end justify-between gap-6">
        <div>
          <h2 className="text-3xl sm:text-4xl xl:text-5xl font-semibold tracking-[-0.03em]">Install</h2>
          <p className="mt-4 text-dim text-lg xl:text-xl max-w-xl xl:max-w-2xl">
            Download a package for amd64 or arm64 from the{' '}
            <a href={RELEASE} className="text-paper underline underline-offset-4 decoration-line hover:decoration-paper">
              v{VERSION} release
            </a>
            , then install it. Needs X11, or XWayland on Wayland.
          </p>
        </div>
        <a
          href={RELEASE}
          className="rounded-lg bg-paper text-ink px-5 py-3 text-sm font-medium hover:bg-white transition-colors"
        >
          Download v{VERSION}
        </a>
      </div>
      <div className="mt-10 grid gap-x-10 gap-y-6 md:grid-cols-2 [&>*]:min-w-0">
        {PACKAGES.map(([name, cmd]) => (
          <div key={name} className={cmd.length > 60 ? 'md:col-span-2' : ''}>
            <div className="text-sm text-dim mb-2">{name}</div>
            <CopyCommand command={cmd} />
          </div>
        ))}
      </div>
      <p className="mt-8 text-sm text-faint">
        A portable tarball that installs into your home directory is on the release page too.
      </p>
    </div>
  </section>
);
