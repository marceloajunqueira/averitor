import { describe, expect, it } from 'vitest';
import { workspaceStateLabel } from '../src/components/workspace-state';

describe('workspaceStateLabel', () => {
  it('usa o estado gravado quando não há processo em andamento', () => {
    expect(workspaceStateLabel('stopped')).toBe('Em pausa');
  });

  it('mostra o build em andamento e a posição na fila', () => {
    expect(workspaceStateLabel('preparing', { kind: 'provision', queued: false })).toBe('Em build');
    expect(workspaceStateLabel('preparing', { kind: 'provision', queued: true, position: 3 })).toBe(
      'Na fila para o build (posição 3)',
    );
  });

  it('mostra a vez na fila para ligar e pausar', () => {
    expect(workspaceStateLabel('stopped', { kind: 'start', queued: true, position: 2 })).toBe(
      'Na fila para ligar (posição 2)',
    );
    expect(workspaceStateLabel('running', { kind: 'stop', queued: true, position: 1 })).toBe(
      'Na fila para pausar (posição 1)',
    );
  });
});
