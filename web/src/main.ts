import { registerCatalog, setLocale } from './i18n';
import enUS from './i18n/en-US.json';
import './app';

registerCatalog('en-US', enUS);
setLocale(navigator.language || 'pt-BR');
