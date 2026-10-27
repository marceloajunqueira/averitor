(function () {
  var P = '__PREFIX__';
  var O = location.origin;

  // Todos os ambientes do portal dividem a mesma origem (só muda o prefixo /w/{slug}) e o navegador separa o
  // armazenamento por origem: sem isto, a interface de um ambiente lê a lista de projetos, a última sessão e os
  // rascunhos de outro. O espaço de nomes é o ID do app (o slug pode ser reaproveitado por outro app depois).
  var NS = 'averitor:' + "__APP__" + ':';

  function scopedStorage(native) {
    function names() {
      var out = [];
      for (var i = 0; i < native.length; i++) {
        var k = native.key(i);
        if (k !== null && k.indexOf(NS) === 0) out.push(k.slice(NS.length));
      }
      return out;
    }
    var api = {
      getItem: function (k) {
        return native.getItem(NS + k);
      },
      setItem: function (k, v) {
        native.setItem(NS + k, String(v));
      },
      removeItem: function (k) {
        native.removeItem(NS + k);
      },
      clear: function () {
        names().forEach(function (k) {
          native.removeItem(NS + k);
        });
      },
      key: function (i) {
        var all = names();
        return i >= 0 && i < all.length ? all[i] : null;
      },
    };
    var own = function (p) {
      return typeof p === 'string' && !Object.prototype.hasOwnProperty.call(api, p) && native.getItem(NS + p) !== null;
    };
    return new Proxy(api, {
      get: function (t, p) {
        if (p === 'length') return names().length;
        if (Object.prototype.hasOwnProperty.call(t, p)) return t[p];
        if (own(p)) return native.getItem(NS + p);
        return Storage.prototype[p];
      },
      set: function (t, p, v) {
        if (typeof p === 'string') native.setItem(NS + p, String(v));
        return true;
      },
      deleteProperty: function (t, p) {
        if (typeof p === 'string') native.removeItem(NS + p);
        return true;
      },
      has: function (t, p) {
        return p === 'length' || p in t || own(p);
      },
      ownKeys: function () {
        return names();
      },
      getOwnPropertyDescriptor: function (t, p) {
        if (!own(p)) return undefined;
        return { value: native.getItem(NS + p), writable: true, enumerable: true, configurable: true };
      },
    });
  }

  ['localStorage', 'sessionStorage'].forEach(function (name) {
    try {
      var scoped = scopedStorage(window[name]);
      Object.defineProperty(window, name, { configurable: true, enumerable: true, get: function () { return scoped; } });
    } catch (e) {
      /* sem armazenamento: a interface trata a falta como de costume */
    }
  });

  // Rascunhos e anexos ficam no IndexedDB (opencode-drafts): o nome do banco também leva o app.
  try {
    var idb = window.indexedDB;
    var nOpen = idb.open, nDelete = idb.deleteDatabase, nList = idb.databases;
    idb.open = function (name, version) {
      return version === undefined ? nOpen.call(idb, NS + name) : nOpen.call(idb, NS + name, version);
    };
    idb.deleteDatabase = function (name) {
      return nDelete.call(idb, NS + name);
    };
    if (nList) {
      idb.databases = function () {
        return nList.call(idb).then(function (list) {
          return list
            .filter(function (d) {
              return d.name.indexOf(NS) === 0;
            })
            .map(function (d) {
              return { name: d.name.slice(NS.length), version: d.version };
            });
        });
      };
    }
  } catch (e) {
    /* sem IndexedDB */
  }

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

  // Idioma da interface: o SPA do Averitor passa ?lang=br|en no quadro (códigos do OpenCode).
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
  // abre o navegador de pastas do contêiner, é trocada pela sessão mais recente dessa pasta (ou por uma nova, se não há).
  var dir = null;
  function getJSON(path) {
    try {
      var x = new XMLHttpRequest();
      x.open('GET', path, false);
      x.send();
      return x.status === 200 ? JSON.parse(x.responseText) : null;
    } catch (e) {
      return null;
    }
  }
  function projectHome() {
    if (dir === null) {
      var info = getJSON('/path');
      dir = (info && info.directory) || '';
    }
    if (!dir) return '';
    var b64 = btoa(unescape(encodeURIComponent(dir))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
    var last = getJSON('/session?roots=true&limit=1&directory=' + encodeURIComponent(dir));
    return '/' + b64 + '/session' + (last && last[0] && last[0].id ? '/' + last[0].id : '');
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
      var home = toRoot(url) ? projectHome() : '';
      return native.call(this, state, title, home || url);
    };
  });
  var start = location.pathname === '/' ? projectHome() : '';
  if (start) history.replaceState(history.state, '', start);

  // Sem escolha de projeto: esconde o seletor e o botão da lista de projetos (o rótulo do botão segue o idioma da interface).
  var css = document.createElement('style');
  css.textContent = '[data-action="prompt-project"],button[aria-label="Home"],button[aria-label="Início"]{display:none!important}';
  document.documentElement.appendChild(css);

  // O painel lateral abre na Revisão (alterações do Git), vazia até a primeira mudança; a pessoa quer ver os arquivos da
  // pasta. Ao aparecer o painel sem outra aba, abre a aba de arquivos uma vez (o último botão da barra é o "+").
  new MutationObserver(function () {
    var tab = document.getElementById('session-side-panel-review-tab');
    var list = tab && tab.closest('[role="tablist"]');
    if (!list || list.dataset.averitorFiles) return;
    list.dataset.averitorFiles = '1';
    if (list.querySelectorAll('[data-slot="tabs-trigger-wrapper"]').length > 1) return;
    var add = list.querySelectorAll('button[data-component="icon-button-v2"]');
    if (add.length > 1) add[add.length - 1].click();
  }).observe(document.documentElement, { childList: true, subtree: true });
})();
