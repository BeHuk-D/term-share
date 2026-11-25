(() => {
  const form = document.getElementById('login-form');
  const input = document.getElementById('token');
  const error = document.getElementById('error');
  const button = form.querySelector('button');

  const params = new URLSearchParams(location.search);
  const code = params.get('code');
  const share = params.get('share');

  async function login(payload, fallback) {
    error.textContent = '';
    try {
      const res = await fetch('/api/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      });
      if (res.ok) {
        location.replace('/');
        return true;
      }
      error.textContent = res.status === 429 ? 'Too many attempts, wait a few minutes.' : fallback;
      return false;
    } catch {
      error.textContent = 'Network error.';
      return false;
    }
  }

  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    if (!(await login({ token: input.value.trim() }, 'Invalid token.'))) input.select();
  });

  const auto = code ? { code } : share ? { share } : null;
  if (auto) {
    button.disabled = true;
    input.disabled = true;
    login(auto, 'This link is invalid or has expired.').then((ok) => {
      if (ok) return;
      button.disabled = false;
      input.disabled = false;
      input.focus();
    });
  } else {
    input.focus();
  }
})();
