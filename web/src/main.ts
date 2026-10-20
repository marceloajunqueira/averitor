import { detectLocale, registerCatalog, setLocale } from './i18n';
import enUS from './i18n/en-US.json';
import './app';

registerCatalog('en-US', enUS);
setLocale(detectLocale());

// O endereço da central entrega o mesmo pacote com <averitor-central> no lugar do aplicativo do tenant; o código da central
// só é baixado ali.
if (document.querySelector('averitor-central')) void import('./central/CentralApp');
