import { LitElement, css, html, nothing, type PropertyValues } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { pageStyles, selectField, textField } from './ui';
import { t } from '../i18n';

type Doc = Record<string, unknown>;

const BOOLS = [
  'autoApprovalEnabled',
  'alwaysAllowReadOnly',
  'alwaysAllowWrite',
  'alwaysAllowExecute',
  'destructiveCommandGuardEnabled',
  'alwaysAllowMcp',
  'alwaysAllowFollowupQuestions',
  'autoCondenseContext',
];
const NUMS = ['autoCondenseContextPercent', 'maxOpenTabsContext', 'maxWorkspaceFiles'];
const LISTS = ['allowedCommands', 'deniedCommands'];
const EFFORTS = ['low', 'medium', 'high'];

const obj = (v: unknown): Doc =>
  v && typeof v === 'object' && !Array.isArray(v) ? (v as Doc) : {};
const clone = (d: Doc): Doc => JSON.parse(JSON.stringify(d)) as Doc;

/**
 * Editor do JSON de importação do Zoo Code: aba de parâmetros (formulário sobre os campos mais usados) e aba com o
 * JSON completo. Emite `zoo-change` (detail = o documento) e `zoo-reset` (voltar ao modelo padrão).
 */
@customElement('zoo-editor')
export class ZooEditor extends LitElement {
  static override styles = [
    pageStyles,
    css`
      :host {
        display: block;
      }
      .tabs {
        display: flex;
        gap: 8px;
        margin-bottom: 12px;
        border-bottom: 1px solid var(--md-sys-color-outline-variant);
      }
      .tabs button {
        padding: 10px 16px;
        border: 0;
        border-bottom: 3px solid transparent;
        background: none;
        color: var(--md-sys-color-on-surface-variant);
        font: inherit;
        cursor: pointer;
      }
      .tabs button[aria-selected='true'] {
        border-bottom-color: var(--md-sys-color-primary);
        color: var(--md-sys-color-primary);
        font-weight: 500;
      }
      .tabs button:disabled {
        opacity: 0.38;
        cursor: default;
      }
      .tabs .grow {
        flex: 1;
      }
      textarea.json {
        width: 100%;
        box-sizing: border-box;
        min-height: 420px;
        padding: 12px;
        border: 1px solid var(--md-sys-color-outline);
        border-radius: 8px;
        background: var(--md-sys-color-surface-container-high);
        color: var(--md-sys-color-on-surface);
        font:
          0.85rem/1.45 ui-monospace,
          SFMono-Regular,
          Menlo,
          monospace;
        tab-size: 2;
        resize: vertical;
      }
      textarea.json:focus-visible {
        outline: 2px solid var(--md-sys-color-primary);
      }
      .row.nums {
        display: grid;
        grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
      }
      .placeholders code {
        display: inline-block;
        margin: 2px 6px 2px 0;
        padding: 2px 8px;
        border-radius: 8px;
        background: var(--md-sys-color-secondary-container);
        color: var(--md-sys-color-on-secondary-container);
        font-size: 0.8rem;
      }
    `,
  ];

  @property({ attribute: false }) value: Doc = {};
  @property({ attribute: false }) placeholders: string[] = [];

  @state() private tab: 'params' | 'json' = 'params';
  @state() private text = '';
  @state() private jsonError = '';
  private lastEmitted = '';

  override willUpdate(changed: PropertyValues): void {
    if (changed.has('value') && JSON.stringify(this.value) !== this.lastEmitted) {
      this.text = JSON.stringify(this.value, null, 2);
      this.jsonError = '';
    }
  }

  private emit(doc: Doc): void {
    this.lastEmitted = JSON.stringify(doc);
    this.dispatchEvent(new CustomEvent('zoo-change', { detail: doc }));
  }

  private global(): Doc {
    return obj(this.value.globalSettings);
  }

  private setGlobal(key: string, v: unknown): void {
    const next = clone(this.value);
    next.globalSettings = { ...obj(next.globalSettings), [key]: v };
    this.emit(next);
  }

  private profileName(): string {
    return String(obj(this.value.providerProfiles).currentApiConfigName ?? '');
  }

  private profile(): Doc {
    return obj(obj(obj(this.value.providerProfiles).apiConfigs)[this.profileName()]);
  }

  private setProfile(key: string, v: unknown): void {
    const next = clone(this.value);
    const pp = obj(next.providerProfiles);
    const configs = obj(pp.apiConfigs);
    configs[this.profileName()] = { ...obj(configs[this.profileName()]), [key]: v };
    pp.apiConfigs = configs;
    next.providerProfiles = pp;
    this.emit(next);
  }

  private show(tab: 'params' | 'json'): void {
    if (tab === 'json') {
      this.text = JSON.stringify(this.value, null, 2);
      this.jsonError = '';
    }
    this.tab = tab;
  }

  private typeJson(text: string): void {
    this.text = text;
    try {
      const doc: unknown = JSON.parse(text);
      if (!doc || typeof doc !== 'object' || Array.isArray(doc))
        throw new Error(t('zoo.json_object'));
      this.jsonError = '';
      this.emit(doc as Doc);
    } catch (e) {
      this.jsonError = e instanceof Error ? e.message : String(e);
    }
  }

  override render() {
    return html`
      <div class="tabs" role="tablist" aria-label=${t('zoo.title')}>
        <button
          role="tab"
          aria-selected=${this.tab === 'params' ? 'true' : 'false'}
          ?disabled=${this.jsonError !== ''}
          @click=${() => this.show('params')}
        >
          ${t('zoo.tab.params')}
        </button>
        <button
          role="tab"
          aria-selected=${this.tab === 'json' ? 'true' : 'false'}
          @click=${() => this.show('json')}
        >
          ${t('zoo.tab.json')}
        </button>
        <span class="grow"></span>
        <md-text-button @click=${() => this.dispatchEvent(new CustomEvent('zoo-reset'))}
          >${t('zoo.reset')}</md-text-button
        >
      </div>
      ${this.tab === 'params' ? this.renderParams() : this.renderJson()}
      <div class="placeholders">
        <p class="hint">${t('zoo.placeholders_hint')}</p>
        ${this.placeholders.map((p) => html`<code>{{${p}}}</code>`)}
      </div>
    `;
  }

  private renderJson() {
    return html`<textarea
        class="json"
        spellcheck="false"
        aria-label=${t('zoo.json')}
        .value=${this.text}
        @input=${(e: Event) => this.typeJson((e.target as HTMLTextAreaElement).value)}
      ></textarea>
      ${this.jsonError ? html`<p class="error" role="alert">${t('zoo.json_invalid', { message: this.jsonError })}</p>` : nothing}`;
  }

  private renderParams() {
    const g = this.global();
    const p = this.profile();
    const hasProfile = this.profileName() !== '' && Object.keys(p).length > 0;
    return html`<div class="form" role="tabpanel">
      <div class="row">
        ${textField(t('zoo.field.language'), String(g.language ?? ''), (v) => this.setGlobal('language', v))}
        ${
          hasProfile
            ? selectField(
                t('zoo.field.reasoningEffort'),
                String(p.reasoningEffort ?? 'medium'),
                EFFORTS.map((e) => [e, t(`zoo.effort.${e}`)] as [string, string]),
                (v) => this.setProfile('reasoningEffort', v),
              )
            : nothing
        }
      </div>
      ${BOOLS.map(
        (k) =>
          html`<label class="check"
            ><md-checkbox
              ?checked=${g[k] === true}
              @change=${(e: Event) => this.setGlobal(k, (e.target as HTMLInputElement).checked)}
            ></md-checkbox
            >${t(`zoo.field.${k}`)}</label
          >`,
      )}
      <div class="row nums">
        ${NUMS.map((k) =>
          textField(
            t(`zoo.field.${k}`),
            typeof g[k] === 'number' ? (g[k] as number) : '',
            (v) =>
              this.setGlobal(k, v.trim() === '' || Number.isNaN(Number(v)) ? undefined : Number(v)),
            { type: 'number' },
          ),
        )}
      </div>
      <div class="row">
        ${LISTS.map((k) => {
          const list = Array.isArray(g[k]) ? (g[k] as unknown[]).map(String) : [];
          return html`<md-outlined-text-field
            type="textarea"
            rows="8"
            label=${t(`zoo.field.${k}`)}
            .value=${list.join('\n')}
            @change=${(e: Event) =>
              this.setGlobal(
                k,
                (e.target as HTMLInputElement).value
                  .split('\n')
                  .map((l) => l.trim())
                  .filter(Boolean),
              )}
          ></md-outlined-text-field>`;
        })}
      </div>
    </div>`;
  }
}
