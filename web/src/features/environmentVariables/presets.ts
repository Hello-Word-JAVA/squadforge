export interface QoderPatPreset {
  key: 'qoder' | 'qodercn' | 'codex' | 'claude' | 'gemini' | 'cursor';
  name:
    | 'QODER_PERSONAL_ACCESS_TOKEN'
    | 'QODERCN_PERSONAL_ACCESS_TOKEN'
    | 'OPENAI_API_KEY'
    | 'ANTHROPIC_API_KEY'
    | 'GEMINI_API_KEY'
    | 'CURSOR_API_KEY';
  tokenUrl: string;
  labelKey:
    | 'presetQoderPat'
    | 'presetQoderCnPat'
    | 'presetCodexKey'
    | 'presetClaudeKey'
    | 'presetGeminiKey'
    | 'presetCursorKey';
  hintKey:
    | 'presetQoderPatHint'
    | 'presetQoderCnPatHint'
    | 'presetCodexKeyHint'
    | 'presetClaudeKeyHint'
    | 'presetGeminiKeyHint'
    | 'presetCursorKeyHint';
  descriptionKey:
    | 'patDescription'
    | 'patDescriptionCn'
    | 'codexKeyDescription'
    | 'claudeKeyDescription'
    | 'geminiKeyDescription'
    | 'cursorKeyDescription';
  guideValueKey?: 'patGuideValue' | 'cliKeyGuideValue';
  openLinkKey?:
    | 'patGuideOpenLink'
    | 'codexGuideOpenLink'
    | 'claudeGuideOpenLink'
    | 'geminiGuideOpenLink'
    | 'cursorGuideOpenLink';
  stepTokenKey?: 'patGuideStepToken' | 'cliKeyGuideStepToken';
}

export const CLI_CREDENTIAL_PRESETS: readonly QoderPatPreset[] = [
  {
    key: 'qoder',
    name: 'QODER_PERSONAL_ACCESS_TOKEN',
    tokenUrl: 'https://qoder.com/account/integrations',
    labelKey: 'presetQoderPat',
    hintKey: 'presetQoderPatHint',
    descriptionKey: 'patDescription',
    guideValueKey: 'patGuideValue',
    openLinkKey: 'patGuideOpenLink',
    stepTokenKey: 'patGuideStepToken',
  },
  {
    key: 'qodercn',
    name: 'QODERCN_PERSONAL_ACCESS_TOKEN',
    tokenUrl: 'https://qoder.cn/account/integrations',
    labelKey: 'presetQoderCnPat',
    hintKey: 'presetQoderCnPatHint',
    descriptionKey: 'patDescriptionCn',
    guideValueKey: 'patGuideValue',
    openLinkKey: 'patGuideOpenLink',
    stepTokenKey: 'patGuideStepToken',
  },
  {
    key: 'codex',
    name: 'OPENAI_API_KEY',
    tokenUrl: 'https://platform.openai.com/api-keys',
    labelKey: 'presetCodexKey',
    hintKey: 'presetCodexKeyHint',
    descriptionKey: 'codexKeyDescription',
    guideValueKey: 'cliKeyGuideValue',
    openLinkKey: 'codexGuideOpenLink',
    stepTokenKey: 'cliKeyGuideStepToken',
  },
  {
    key: 'claude',
    name: 'ANTHROPIC_API_KEY',
    tokenUrl: 'https://console.anthropic.com/settings/keys',
    labelKey: 'presetClaudeKey',
    hintKey: 'presetClaudeKeyHint',
    descriptionKey: 'claudeKeyDescription',
    guideValueKey: 'cliKeyGuideValue',
    openLinkKey: 'claudeGuideOpenLink',
    stepTokenKey: 'cliKeyGuideStepToken',
  },
  {
    key: 'gemini',
    name: 'GEMINI_API_KEY',
    tokenUrl: 'https://aistudio.google.com/apikey',
    labelKey: 'presetGeminiKey',
    hintKey: 'presetGeminiKeyHint',
    descriptionKey: 'geminiKeyDescription',
    guideValueKey: 'cliKeyGuideValue',
    openLinkKey: 'geminiGuideOpenLink',
    stepTokenKey: 'cliKeyGuideStepToken',
  },
  {
    key: 'cursor',
    name: 'CURSOR_API_KEY',
    tokenUrl: 'https://www.cursor.com/settings',
    labelKey: 'presetCursorKey',
    hintKey: 'presetCursorKeyHint',
    descriptionKey: 'cursorKeyDescription',
    guideValueKey: 'cliKeyGuideValue',
    openLinkKey: 'cursorGuideOpenLink',
    stepTokenKey: 'cliKeyGuideStepToken',
  },
];

export const QODER_PAT_PRESETS = CLI_CREDENTIAL_PRESETS;
