import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { App } from './App.tsx';
import { startAppearance } from './lib/appearance.ts';
import { createQueryClient } from './lib/queryClient.ts';
import { createAppRouter } from './router.tsx';
import './styles/index.css';

// The stored theme and colour mode, before the first render paints.
startAppearance();

const queryClient = createQueryClient();
const router = createAppRouter({ queryClient });

const root = document.getElementById('root');
if (!root) throw new Error('#root element not found');

createRoot(root).render(
  <StrictMode>
    <App router={router} queryClient={queryClient} />
  </StrictMode>,
);
