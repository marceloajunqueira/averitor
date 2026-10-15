import { useEffect, useState } from 'react';

export default function App() {
  const [status, setStatus] = useState('verificando...');

  useEffect(() => {
    fetch('api/health')
      .then((res) => res.json())
      .then((data: { status: string }) => setStatus(data.status))
      .catch(() => setStatus('indisponível'));
  }, []);

  return (
    <main className="app">
      <header className="brand-header">
        <img
          src="brand/{{brand.logo_file}}"
          alt={"{{brand.name}}"}
          className="brand-logo"
          onError={(e) => {
            e.currentTarget.style.display = 'none';
          }}
        />
      </header>
      <h1>Novo aplicativo</h1>
      <p>Este é o modelo inicial. Converse com o assistente para construir a ferramenta.</p>
      <p className="muted">Servidor: {status}</p>
    </main>
  );
}
