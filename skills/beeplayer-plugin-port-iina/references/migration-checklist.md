# Migration checklist

- Create a BeePlayer v2 manifest with stable identity, explicit permissions, and allowed request domains.
- Update runtime globals and player events to the BeePlayer namespace.
- Use `window.beeplayer` in plugin WebViews.
- Declare an i18n catalog for localized labels and configuration fields.
- Verify the entry points in the offline harness and pack a `.beeplugin` archive.
