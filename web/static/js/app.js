/**
 * EduSync AD: minimal client state (Alpine.js).
 *
 * Project rule: the server does all the work. This file only handles
 * two display preferences (theme, language), which it immediately persists in
 * config.json: the same preferences as the Python version.
 */
function edusync() {
  return {
    theme: document.documentElement.classList.contains('sombre') ? 'sombre' : 'clair',
    langue: document.documentElement.lang || 'fr',

    /** Switches light/dark and saves the choice on the server side. */
    basculerTheme() {
      this.theme = this.theme === 'sombre' ? 'clair' : 'sombre';
      document.documentElement.classList.toggle('sombre', this.theme === 'sombre');
      enregistrer('/theme', { theme: this.theme });
    },
  };
}

/** Sends a preference to the server without reloading the page. */
function enregistrer(url, donnees) {
  var corps = new URLSearchParams(donnees).toString();
  return fetch(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body: corps,
    credentials: 'same-origin',
    keepalive: true,
  }).catch(function (erreur) {
    console.warn('EduSync : préférence non enregistrée', erreur);
  });
}

/* ── AD explorer ─────────────────────────────────────────────────────── */

// Shared state of the explorer (node selection in the tree).
document.addEventListener('alpine:init', function () {
  Alpine.store('explorer', { selection: '' });
});

// Lazy loading of the children of a tree node: triggered by
// the "arbre-noeud-developpe" event emitted on expansion. The response is an
// explorer_tree.html fragment; only its child <li> elements are injected.
document.addEventListener('arbre-noeud-developpe', function (evenement) {
  var dn = evenement.detail && evenement.detail.dn;
  if (!dn) return;

  var noeud = document.querySelector('li[data-dn="' + CSS.escape(dn) + '"]');
  if (!noeud) return;
  var lazy = noeud.querySelector(':scope > ul > li[data-lazy-dn]');
  // Missing (already loaded) or request in progress: only go once.
  if (!lazy || lazy.dataset.charge === 'encours' || lazy.dataset.charge === 'fait') return;

  lazy.dataset.charge = 'encours';
  fetch('/app/explorer/tree?parent_dn=' + encodeURIComponent(dn) + '&include_groups=1', {
    headers: { 'HX-Request': 'true' },
    credentials: 'same-origin',
  })
    .then(function (reponse) {
      if (!reponse.ok) throw new Error('HTTP ' + reponse.status);
      return reponse.text();
    })
    .then(function (html) {
      if (!lazy.isConnected) return;
      var gabarit = document.createElement('template');
      gabarit.innerHTML = html;
      var ul = gabarit.content.querySelector('ul.explorer-tree');
      var enfants = ul
        ? Array.prototype.filter.call(ul.children, function (li) {
            return li.hasAttribute('data-dn');
          })
        : [];
      if (enfants.length === 0) {
        // No child: replace the spinner with the translated message.
        var vide = lazy.querySelector('[data-lazy-vide]');
        lazy.textContent = '';
        if (vide) {
          vide.classList.remove('hidden');
          lazy.appendChild(vide);
        }
        lazy.dataset.charge = 'fait';
        return;
      }
      enfants.forEach(function (li) {
        lazy.parentNode.insertBefore(li, lazy);
      });
      lazy.remove();
    })
    .catch(function () {
      // Silent fallback: the spinner goes idle, the next expansion
      // will send the request again.
      lazy.dataset.charge = '';
    });
});
