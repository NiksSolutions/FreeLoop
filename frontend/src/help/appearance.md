# Appearance and styles

**Settings → Appearance** sets how the window looks: the theme, the text size and the language, the fonts, the colors, and styles that keep fonts and colors under a name.

## Fonts and colors

One font is for text: the interface and messages. The other is for code: code blocks, tool output, diffs and the terminal. A font that is not on this computer shows the app's own font instead.

Each font has a **Weight** beside it, from Light to Semibold, Regular being the app's own. Headings and bold text move with the text's weight and stay bolder than it; bold text in the terminal does the same with the code's. A font without the weight chosen shows the nearest it has. In `config.yaml` the weights are `ui.textWeight` and `ui.codeWeight`, any of 100 to 900 in steps of 100.

Colors are set for the light and the dark appearance apart, and a change shows at once. Freeloop warns when text becomes hard to read. The colors are kept in `colors.json` in the data folder, which can also be edited by hand.

## Provider marks

What a session runs on shows in the sidebar and on its pane as a small mark. For llama.cpp, OpenRouter and vLLM it is the project's logo, which their makers let other apps show; for the rest it is a colour and two letters. Under **Provider marks** you can change a mark's colour, type its letters, or choose a picture of your own with **Picture…**. For a provider or agent whose logo Freeloop does not include, such as Claude Code, OpenAI or Gemini, **Official logo** fetches it from its maker's own website when you click it; that is the only time Freeloop contacts that site, and never with Local only on. The picture is scaled down to a small PNG and kept in `config.yaml`, on this computer only.

## Styles

A style keeps the two fonts and the colors of both appearances under a name, so you can switch between looks in one step. Theme, text size, the fonts' weights and language are not part of a style.

Freeloop comes with seven styles, listed under **Built in**: Niks Theme, Solarized, Nord, Gruvbox, Rosé Pine, Dracula and Obsidian Default. Each also colours the usage charts in its own hues. A built-in style is chosen and saved as new like any other but is never updated or deleted: to make one your own, choose it, change what you like and save it as a new style. When a new version of Freeloop changes a built-in style you chose, your look follows it, unless you changed a font or a colour since; then it stays as it is, shown as changed, and **Revert** takes the new version.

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
