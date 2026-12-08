# Forgiveness of the Shared balance

Sometimes Carla owes Javi and he decides not to collect. A **Forgiveness** brings the **Shared balance** down (to zero by default) and leaves a visible trace. Only Javi can forgive, only while Carla owes him, and never more than the balance at that moment. Vocabulary in [GLOSSARY.md](../../GLOSSARY.md).

- **Own `forgiveness` table** (date, amount), not an expense/income row: those feed Javi's totals, and his totals already include the forgiven money (he paid each shared expense in full and never got Carla's half back). A row there would count it twice.
- **Not a Settlement either**: a Settlement implies a real transfer. Entering a partial Forgiveness as a Carla → Javi Settlement would store an income that never arrived.
- **Optional amount, whole balance by default**: the common case is one tap, and a partial Forgiveness needs no money to move first.
- **It comes off the balance as shown** (already rounded to the cent), so forgiving the whole displayed balance always reaches zero, even on an odd cent. Nothing is frozen: editing an older shared record afterwards can make the balance non-zero again.
- **An action on the balance, not an entry line**: a "Forgive" button and a small form, no new text syntax.
- **Deletable by Javi only, never editable**: its amount was the balance at that instant. Listed in the Shared tab for both users, outside the day total.
