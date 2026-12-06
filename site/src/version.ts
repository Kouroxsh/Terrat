import pkg from '../package.json';

// The site's package.json version is bumped with every release, so the
// version shown and the download links follow it without hand edits.
export const VERSION = pkg.version;
export const REPO = 'https://github.com/Kouroxsh/Terrat';
export const RELEASE = `${REPO}/releases/tag/v${VERSION}`;
