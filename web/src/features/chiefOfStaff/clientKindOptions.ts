import type { TFunction } from 'i18next';

export const CHIEF_CREATABLE_CLIENT_KINDS = [
  'QODER_CLI',
  'QODER_CN_CLI',
  'CLAUDE_CODE',
  'CODEX_CLI',
  'CURSOR_CLI',
  'GEMINI_CLI',
  'OPENCODE_CLI',
  'CUSTOM_CLI',
] as const;

export function buildGuidedClientKindOptions(t: TFunction<'workspaceGuide'>) {
  return [
    { value: 'QODER_CLI', label: t('setup.clientQoder') },
    { value: 'QODER_CN_CLI', label: t('setup.clientQoderCn') },
    { value: 'CLAUDE_CODE', label: t('setup.clientClaude') },
    { value: 'CODEX_CLI', label: t('setup.clientCodex') },
    { value: 'CURSOR_CLI', label: t('setup.clientCursor') },
    { value: 'GEMINI_CLI', label: t('setup.clientGemini') },
    { value: 'OPENCODE_CLI', label: t('setup.clientOpencode') },
    { value: 'CUSTOM_CLI', label: t('setup.clientCustom') },
  ];
}

export function buildSetupPanelClientKindOptions(t: TFunction<'chiefOfStaff'>) {
  return [
    { value: 'QODER_CLI', label: t('qoder') },
    { value: 'QODER_CN_CLI', label: t('qoderCn') },
    { value: 'CLAUDE_CODE', label: t('claude') },
    { value: 'CODEX_CLI', label: t('codex') },
    { value: 'CURSOR_CLI', label: t('cursor') },
    { value: 'GEMINI_CLI', label: t('gemini') },
    { value: 'OPENCODE_CLI', label: t('opencode') },
    { value: 'CUSTOM_CLI', label: t('custom') },
  ];
}
