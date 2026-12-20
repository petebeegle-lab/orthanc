import type {SidebarsConfig} from '@docusaurus/plugin-content-docs';

// Every page in ../docs, in reading order. decisions.md sits last.
const sidebars: SidebarsConfig = {
  docs: [
    'intro',
    'install',
    'lanes',
    'labels',
    'configuration',
    'helm',
    'cli',
    'decisions',
  ],
};

export default sidebars;
