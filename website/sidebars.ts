import type {SidebarsConfig} from '@docusaurus/plugin-content-docs';

// Every page in ../docs, in reading order. decisions.md sits last.
const sidebars: SidebarsConfig = {
  docs: [
    'intro',
    'install',
    'lanes',
    'configuration',
    'helm',
    'dashboard',
    'metrics',
    'cli',
    'decisions',
  ],
};

export default sidebars;
