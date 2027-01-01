# Appearance and styles

**Settings → Appearance** sets how the window looks: the theme, the text size and the language, the fonts, the colors, and styles that keep fonts and colors under a name.

## Fonts and colors

One font is for text: the interface and messages. The other is for code: code blocks, tool output, diffs and the terminal. A font that is not on this computer shows the app's own font instead.

![Settings → Appearance](appearance)

Each font has a **Weight** beside it, from Light to Semibold, Regular being the app's own. Headings and bold text move with the text's weight and stay bolder than it; bold text in the terminal does the same with the code's. A font without the weight chosen shows the nearest it has. In `config.yaml` the weights are `ui.textWeight` and `ui.codeWeight`, any of 100 to 900 in steps of 100.

A style sets all colors at once; **Set each color yourself** under **Colors** opens the list of them. Colors are set for the light and the dark appearance apart, and a change shows at once. FreeLoop warns when text becomes hard to read. The colors are kept in `colors.json` in the data folder, which can also be edited by hand.

## Glass

**Glass** draws the sidebar, the panels, the tab bars, menus and the message box as translucent, blurred glass over a soft backdrop in the colours of your style; the conversation and the other places you read stay nearly solid. On a Mac the content then runs under the window's buttons, and the window drags from the strip along its top. **Window opacity** makes the whole window see-through, text included, from 100% down to 80%. Both apply at once, without a restart. When the system asks for reduced transparency or more contrast, glass is drawn solid. In `config.yaml` they are `ui.glass` and `ui.windowOpacity`.

## Provider marks

What a session runs on shows in words in the sidebar, and on its pane as a small mark: two letters in an outline, in the colour of what it runs on. The bar before a session in the sidebar is its project's colour, not the mark's. Under **Provider marks** you can change a mark's colour, type its letters, or choose a picture of your own with **Picture…**. FreeLoop shows no maker's logo and fetches none; a picture you choose is scaled down to a small PNG and kept in `config.yaml`, on this computer only.

## Styles

A style keeps the two fonts and the colors of both appearances under a name, so you can switch between looks in one step. Theme, text size, the fonts' weights and language are not part of a style.

FreeLoop comes with seven styles, listed under **Built in**: Niks Theme, Solarized, Nord, Gruvbox, Rosé Pine, Dracula and Obsidian Default. Each also colours the usage charts in its own hues. A built-in style is chosen and saved as new like any other but is never updated or deleted: to make one your own, choose it, change what you like and save it as a new style. When a new version of FreeLoop changes a built-in style you chose, your look follows it, unless you changed a font or a colour since; then it stays as it is, shown as changed, and **Revert** takes the new version.

- **Save as new…** saves the fonts and colors on screen as a style.
- Choose a style under **Style**, or type "Style" in the command palette, to switch to it.
- After a change to a font or a color, the style shows as changed. **Update style** keeps the change in the style; **Revert** goes back to what the style holds.
- Switching away from fonts and colors that no style holds asks first, since they would be lost.

## Share a style

Each style is a file in the `styles` folder of the data folder, which the button {{Show in Finder|Show in File Explorer|Show in file manager}} opens. To share a style, send its file. To add one, put the file in that folder: it shows in the list within a second.

```
{
  "version": 1,
  "name": "Paper",
  "textFont": "Inter",
  "codeFont": "",
  "light": { "accent": "#7c3aed", "bg": "#fdfcf8" },
  "dark": {}
}
```

The file's name, in lower-case letters, digits and dashes, is the style's ID. A style holds only font names and colors written as hex or `rgb()`, so a style from someone else cannot load anything from the internet or change anything but the look. A value that is neither is reported in Settings and left out.
