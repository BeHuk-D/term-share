(() => {
  const form = document.getElementById('login-form');
  const input = document.getElementById('token');
  const error = document.getElementById('error');

  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    error.textContent = '';
    try {
      const res = await fetch('/api/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ token: input.value.trim() }),
      });
      if (res.ok) {
        location.replace('/');
        return;
      }
      error.textContent = res.status === 429 ? 'Too many attempts, wait a few minutes.' : 'Invalid token.';
      input.select();
    } catch {
      error.textContent = 'Network error.';
    }
  });

  input.focus();
})();
