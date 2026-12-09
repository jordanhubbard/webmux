import { afterEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { SessionNavigator } from '@frontend/components/SessionNavigator';

afterEach(() => { document.getElementById('webmux-session-navigation')?.remove(); });
it('uses one menu-bar control, filters duplicate labels, and selects the exact current session again', async () => {
 const host=document.createElement('div');host.id='webmux-session-navigation';document.body.append(host);
 const onSelect=vi.fn();
 const entries=Array.from({length:54},(_,i)=>({id:`session-${i}`,label:'localhost · tmux',detail:`sparky · row ${i+1} · #session-${i}`,minimized:i===53}));
 render(<SessionNavigator entries={entries} selected="session-53" onSelect={onSelect} />);
 const trigger=await within(host).findByRole('button',{name:'Go to session'});
 expect(trigger).toHaveTextContent('Sessions (54)');
 expect(screen.queryByRole('dialog',{name:'Go to session'})).toBeNull();
 fireEvent.click(trigger);
 const popup=screen.getByRole('dialog',{name:'Go to session'});
 expect(popup).toHaveTextContent('54 total · 1 minimized');
 fireEvent.change(within(popup).getByRole('textbox',{name:'Find a session'}),{target:{value:'#session-53'}});
 expect(within(popup).getAllByRole('button')).toHaveLength(1);
 fireEvent.click(within(popup).getByRole('button'));
 expect(onSelect).toHaveBeenLastCalledWith('session-53');
 fireEvent.click(trigger);fireEvent.change(screen.getByRole('textbox',{name:'Find a session'}),{target:{value:'#session-53'}});
 fireEvent.click(screen.getByTestId('session-option-session-53'));
 expect(onSelect).toHaveBeenCalledTimes(2);
});

it('closes with Escape and restores menu-button focus without selecting a session', async () => {
 const onSelect=vi.fn();render(<SessionNavigator entries={[{id:'one',label:'Project',detail:'host'}]} selected={null} onSelect={onSelect} />);
 const trigger=screen.getByRole('button',{name:'Go to session'});fireEvent.click(trigger);
 await waitFor(()=>expect(screen.getByRole('textbox',{name:'Find a session'})).toHaveFocus());
 fireEvent.keyDown(screen.getByRole('textbox',{name:'Find a session'}),{key:'Escape'});
 expect(screen.queryByRole('dialog',{name:'Go to session'})).toBeNull();expect(trigger).toHaveFocus();expect(onSelect).not.toHaveBeenCalled();
});
