(function () {
  var P = '__PREFIX__';
  var O = location.origin;

  // O agente de conversa foi feito para a raiz do domínio: prefixa os caminhos absolutos de mesma origem.
  function fx(u) {
    if (typeof u !== 'string') return u;
    if (u.charAt(0) === '/' && u.charAt(1) !== '/' && u.indexOf(P + '/') !== 0) return P + u;
    if (u.indexOf(O + '/') === 0 && u.indexOf(O + P + '/') !== 0) return O + P + u.slice(O.length);
    return u;
  }

  var nativeFetch = window.fetch;
  window.fetch = function (input, init) {
    if (typeof input === 'string') input = fx(input);
    else if (input instanceof URL) input = fx(input.href);
    else if (input && input.url) input = new Request(fx(input.url), input);
    return nativeFetch.call(this, input, init);
  };

  var nativeOpen = XMLHttpRequest.prototype.open;
  XMLHttpRequest.prototype.open = function (method, url) {
    arguments[1] = fx(String(url));
    return nativeOpen.apply(this, arguments);
  };

  var NativeES = window.EventSource;
  if (NativeES) {
    window.EventSource = function (url, config) {
      return new NativeES(fx(String(url)), config);
    };
    window.EventSource.prototype = NativeES.prototype;
  }

  var NativeWS = window.WebSocket;
  window.WebSocket = function (url, protocols) {
    var s = String(url);
    var m = s.match(/^wss?:\/\/[^/]+/);
    if (m && m[0].replace(/^ws/, 'http') === O && s.indexOf(m[0] + P + '/') !== 0) s = m[0] + P + s.slice(m[0].length);
    return protocols ? new NativeWS(s, protocols) : new NativeWS(s);
  };
  window.WebSocket.prototype = NativeWS.prototype;
  ['CONNECTING', 'OPEN', 'CLOSING', 'CLOSED'].forEach(function (k) {
    window.WebSocket[k] = NativeWS[k];
  });

  ['Worker', 'SharedWorker'].forEach(function (name) {
    var Native = window[name];
    if (!Native) return;
    window[name] = function (url, options) {
      return new Native(fx(String(url)), options);
    };
    window[name].prototype = Native.prototype;
  });

  // Tema escuro fixo (a interface lê esta chave antes de iniciar).
  try {
    localStorage.setItem('opencode-color-scheme', 'dark');
  } catch (e) {
    /* sem armazenamento: vale o tema do sistema */
  }

  // Idioma da interface: o SPA do Craftero passa ?lang=br|en no quadro (códigos do OpenCode).
  try {
    var lang = new URLSearchParams(location.search).get('lang');
    if (lang === 'br' || lang === 'en') localStorage.setItem('opencode.global.dat:language', JSON.stringify({ locale: lang }));
  } catch (e) {
    /* sem armazenamento: vale o idioma do navegador */
  }

  // O roteador da interface enxerga a raiz; a URL real do quadro continua sob o prefixo no servidor.
  if (location.pathname.indexOf(P) === 0) {
    history.replaceState(history.state, '', (location.pathname.slice(P.length) || '/') + location.search + location.hash);
  }

  // A pessoa não escolhe projeto: o ambiente tem uma pasta só (a do app). A raiz da interface, que lista projetos e
  // abre o navegador de pastas do contêiner, é trocada pela conversa dessa pasta.
  var home = null;
  function projectHome() {
    if (home !== null) return home;
    home = '';
    try {
      var x = new XMLHttpRequest();
      x.open('GET', '/path', false);
      x.send();
      var dir = x.status === 200 && JSON.parse(x.responseText).directory;
      if (dir) {
        var b64 = btoa(unescape(encodeURIComponent(dir))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
        home = '/' + b64 + '/session';
      }
    } catch (e) {
      /* sem a pasta, a interface segue como veio */
    }
    return home;
  }
  function toRoot(url) {
    if (url === undefined || url === null) return false;
    try {
      var u = new URL(String(url), location.href);
      return u.origin === O && u.pathname === '/';
    } catch (e) {
      return false;
    }
  }
  ['pushState', 'replaceState'].forEach(function (name) {
    var native = history[name];
    history[name] = function (state, title, url) {
      if (toRoot(url) && projectHome()) url = home;
      return native.call(this, state, title, url);
    };
  });
  if (location.pathname === '/' && projectHome()) history.replaceState(history.state, '', home);

  // Sem escolha de projeto: esconde o seletor e o botão da lista de projetos (o rótulo do botão segue o idioma da interface).
  var css = document.createElement('style');
  css.textContent = '[data-action="prompt-project"],button[aria-label="Home"],button[aria-label="Início"]{display:none!important}';
  document.documentElement.appendChild(css);
})();
