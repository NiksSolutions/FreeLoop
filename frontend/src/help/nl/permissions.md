# Toestemmingen en het beleid

Hoe FreeLoop beslist wat een agent mag doen, en hoe dat te veranderen is.

## Hoe een verzoek wordt gecontroleerd

Elke keer dat een bestand wordt gelezen of bewerkt, elke opdracht en elke aanroep van een hulpprogramma gaat naar één toestemmingscontrole, voor de ingebouwde agent en externe agents gelijk. Die kijkt naar beschermde paden, weigerregels, de modus en toestaanregels, in die volgorde, en legt alles wat geen daarvan beslist ter beslissing voor.

Niets wordt goedgekeurd omdat de tijd om is. Elke beslissing wordt vastgelegd in het transcript, met wie haar nam.

> Een externe agent zoals Claude Code voert sommige hulpprogramma's uit in zijn eigen proces. Wat hij doet zonder te vragen, bereikt FreeLoop nooit.

## Een modus kiezen

Het modusmenu naast het berichtvak toont de huidige modus.

| Modus | Wat hij doet |
| --- | --- |
| **Vragen** | Lezen binnen het project gaat door. Wijzigingen en opdrachten vragen, tenzij een regel beslist. |
| **Wijzigingen accepteren** | Wijzigingen binnen het project gaan door. Opdrachten vragen nog steeds, net als wijzigingen aan bestanden waar andere programma's later naar handelen, zoals `AGENTS.md` of `.github`. |
| **Plannen** | Alleen lezen. De agent stelt een plan voor ter goedkeuring; al het andere wordt tot dan geweigerd. |
| **Automatisch** | De agent keurt zelf goed. Alleen sommige agents bieden dit, en FreeLoop ziet alleen waar ze nog naar vragen. |
| **Omzeilen** | Aanroepen draaien zonder te vragen. Beschermde paden, weigerregels en hook-opdrachten blijven gelden. |

> Nieuwe sessies starten in Vragen, Wijzigingen accepteren of Plannen. Automatisch of Omzeilen wordt binnen een sessie gekozen, en alleen in een vertrouwd project. Omzeilen vereist eerst **Omzeilmodus kiesbaar maken voor een sessie** in Instellingen → Toestemmingen. Een opdracht die een sandbox verlaat, vraagt elke keer, ook bij omzeilen.

**Subagents.** De ingebouwde agent kan een taak aan een subagent overdragen. Die draait op het model van de sessie en in haar modus, of in Vragen als de sessie in Automatisch of Omzeilen staat. Vraag je de agent om subagents op een ander model, of om subagents die zonder vragen werken, dan toont hij je een formulier: je kiest het model en de modus waarin zijn subagents vanaf dan draaien, tot hij opnieuw vraagt of FreeLoop opnieuw start. Omzeilen wordt alleen aangeboden waar je het voor een sessie zou kunnen kiezen, en zolang de sessie plant, lezen haar subagents alleen.

## Regels

Een regel noemt een hulpprogramma en optioneel een opdracht of pad, en staat het toe of weigert het. Globale regels komen uit Instellingen → Beleid of van **Altijd: overal** en staan in `rules.yaml`. **Altijd: deze sessie** bewaart een regel die met de sessie eindigt. Ook omgevingen, profielen en vertrouwde projecten kunnen regels meebrengen, maar de regels van een project kunnen alleen weigeren.

![De pagina Beleid, met een controle en drie weigerregels](policy)

- Een weigerregel gaat voor op elk niveau en in elke modus, omzeilen inbegrepen.
- Een toestaanregel heft nooit de planmodus of beschermde paden op.
- Een weigerregel op een pad die `write_file` of `edit_file` noemt, geldt voor beide en voor de wijzigingen van een externe agent, die als `edit_file` worden beoordeeld. Een toestaanregel geldt alleen voor het hulpprogramma dat ze noemt.
- Een shell-regel die eindigt op een spatie en `*`, zoals `git push *`, past op een voorvoegsel en keurt alleen één eenvoudige opdracht goed, nooit een keten, pipe of omleiding. Hetzelfde geldt voor `*` alleen, dat op elke opdracht past. Op elke andere plek staat de `*` alleen voor zichzelf: `git push*` houdt geen push tegen, en FreeLoop zegt dat bij zo'n regel.
- Een shell-weigerregel past op de woorden die de shell uitvoert: `git "push"`, `git p\ush`, `noglob git push`, `eval "git push"` en `sh -c 'git push'` zijn allemaal `git push`, en vlagletters gelden als verzameling: een regel op `rm -rf *` stopt ook `rm -fr`, `rm -r -f`, `rm -rfv` en `rm --recursive --force`. Een regel die op `*` eindigt, vindt haar vlaggen overal in het commando: `git push --force *` stopt ook `git push origin main --force` en `git push -f origin`. Een lange optie is een eigen woord, dus `--force-with-lease` heeft een eigen regel nodig.
- Een opdracht die zijn programma of subopdracht pas bij het uitvoeren samenstelt, zoals `$a push` of `git "$sub"`, is niet met een weigerregel te vergelijken. Zolang een shell-weigerregel van toepassing kan zijn, keurt geen toestaanregel hem goed (er wordt gevraagd) en weigert de omzeilmodus hem. Ook in de sandbox, waar andere opdrachten zonder vragen draaien, wordt er dan gevraagd, net als bij een opdracht met een variabele die een woord of een vlag van de regel kan zijn, zoals `rm -f "$x"` bij een regel op `rm -rf *`. De omzeilmodus voert die wel uit: een woord of een vlag uit een variabele ziet hij niet.
- Een weigerregel voor een MCP-hulpprogramma, zoals `mcp__github__delete_*`, geldt ook voor externe agents. `mcp__github__*` sluit de hele server af, en een externe agent krijgt die dan niet eens. Een toestaanregel voor een MCP-hulpprogramma geldt alleen voor de ingebouwde agent.
- Gemini CLI en Copilot CLI zeggen niet naar welk MCP-hulpprogramma ze vragen. Zolang een weigerregel er een noemt, wordt bij elke MCP-aanroep van hen gevraagd, en weigert de omzeilmodus die. Codex en Copilot CLI voeren een hulpprogramma zonder te vragen uit als de server het als alleen-lezen aanmerkt; alleen de hele server afsluiten houdt dat tegen.
- Gemini CLI noemt de opdracht waar het naar vraagt niet zo dat de regels die kunnen lezen. Bij elk van zijn opdrachten wordt gevraagd, wat de toestaanregels ook zeggen, en de omzeilmodus weigert die zolang er een weigerregel voor opdrachten is.
- Wat de instellingen van Claude Code, Gemini CLI en OpenCode toestaan, de eigen of die van een vertrouwd project, telt hier niet: er wordt gevraagd tot een regel in FreeLoop het toestaat. **Importeren uit Claude Code…** in Instellingen → Gegevens kopieert de eigen regels daarvan. Wat de instellingen van Claude Code weigeren, blijft geweigerd. Bij wat die van Gemini CLI of OpenCode weigeren, wordt in plaats daarvan gevraagd, en de omzeilmodus staat het toe; voeg daarvoor ook in FreeLoop een weigerregel toe.
- goose vraagt niet naar een hulpprogramma dat in goose zelf op altijd toestaan staat, dus daarvoor geldt geen regel. Een script in de Code Mode van goose, en een subagent die vanuit een recept of met een andere agent als aanbieder wordt gestart, kunnen opdrachten uitvoeren waar het niet naar vraagt: zolang er een weigerregel voor opdrachten is, wordt bij elk daarvan gevraagd, en weigert de omzeilmodus die.
- goose kan een andere agent als aanbieder uitvoeren, zoals Claude Code of Copilot CLI. Het zegt niet naar wat voor aanroep die agent vraagt, dus wordt bij elke aanroep gevraagd, wat de toestaanregels ook zeggen, en weigert de omzeilmodus die. Met `gemini-cli`, `cursor-agent`, `pi-acp` of `codex` als aanbieder zou niemand iets worden gevraagd, dus start goose dan niet: met `goose configure` een andere aanbieder kiezen, of Gemini CLI of Codex zelf in FreeLoop starten.

Op een goedkeuringskaart bewaart **Altijd toestaan** een regel voor precies die opdracht of dat pad. Als één regel de aanroep niet kan dekken, zoals bij een aanroep op meerdere bestanden, wordt de aanroep één keer toegestaan en niets bewaard. Hetzelfde geldt voor **Altijd: overal** bij een opdracht die iets bevat dat op een wachtwoord of token lijkt en dat in een regel in `rules.yaml` zou blijven staan; de kaart zegt dat vóór de keuze, en Instellingen → Beleid markeert zo'n eerder bewaarde regel. De andere antwoorden zijn **Eén keer toestaan** en **Weigeren**. De sneltoetsen zijn ⌘↩, ⌘⇧↩ en ⌘⇧⌫.

> Een weigerregel kan niet tegenhouden wat een externe agent doet zonder te vragen, omdat dat FreeLoop nooit bereikt. Dat geldt voor alles wat de regels van Codex toestaan (de eigen in `~/.codex/rules` en die van een vertrouwd project), en voor opdrachten waarvan een agent weet dat ze alleen lezen, zoals `ls`. Instellingen → Beleid somt het per agent op. Claude Code is de uitzondering: het krijgt de weigerregels bij het starten, dus ze gelden ook in zijn automatische modus.

In een vertrouwd project geldt een nieuwe weigerregel voor opdrachten bij Claude Code meteen. Een regel voor bestanden of MCP-tools geldt voor wat het zonder vragen doet zodra het opnieuw start: gebruik daarvoor **Agent herstarten zodra hij vrij is** op het tabblad **Instellingen** van de sessie. Hetzelfde geldt voor een verwijderde weigerregel. Een aanroep die Claude Code zo zelf weigert, staat in de sessie als mislukt.

## Beschermde paden en geheime bestanden

Sommige plekken worden nooit gelezen of beschreven, in geen enkele modus, wat een regel ook zegt. Daaronder vallen `~/.ssh`, `~/.aws`, de {{sleutelhangerbestanden|bestanden met referenties|sleutelbosbestanden}}, browsergegevens, aanmeldbestanden van andere hulpprogramma's en de gegevensmap van FreeLoop. Instellingen → Beleid toont ze onder **Beschermde paden**.

Een eigen pad beschermt het tabblad **Instellingen** van de sessie in het rechterpaneel, het tandwiel: onder Rechten met **Beschermen**, voor die sessie of voor alle sessies. Dat bewaart een weigerregel voor elk hulpprogramma op het pad en alles daaronder, die in elke modus geldt, ook in de omzeilmodus, en in de sandbox; **Verwijderen** haalt hem weg. De ingebouwde zijn niet te verwijderen.

In een project:

- Agents schrijven nooit in `.git` of `.freeloop`, en nooit buiten het project.
- Lezen buiten het project vraagt.
- Ook het lezen van een bestand waarvan de naam zegt dat het geheimen bevat, zoals `.env`, vraagt, tenzij een toestaanregel het dekt of de sessie in omzeilmodus is. Een zoekopdracht over een map laat zulke bestanden weg en zegt welke, tenzij je ze noemt in het pad of de include; dat vraagt.

> Deze controles gelden voor de bestandshulpprogramma's. Een goedgekeurde shell-opdracht draait met de rechten van het eigen account, tenzij de omgeving een sandbox heeft.

Een sessie kan in meer mappen werken dan de eigen, zoals een app en de bibliotheek ervan. In het tabblad **Instellingen** van de sessie opent **Map toevoegen…** onder Mappen de mapkiezer van het systeem; de sessie leest en schrijft dan in die map zoals in het project, volgens dezelfde regels: nooit in de `.git` of `.freeloop` ervan, en bestanden met geheimen vragen eerst. **Verwijderen** haalt de map weer weg, en **Onthouden voor dit project** geeft de map ook aan de volgende sessies van het project; de lijst staat in de gegevens van FreeLoop, nooit in het project. De `AGENTS.md` van de map wordt alleen gelezen als het een vertrouwd project is. Git, het tabblad Diff, checkpoints en `@`-vermeldingen blijven bij de eigen map van de sessie. In de sandbox schrijven ook opdrachten daar, met dezelfde gesloten mappen. Een externe agent zoals Claude Code hoort bij het starten van de mappen, waar hij ze kan opnemen, en een wijziging bereikt hem wanneer hij opnieuw start. In Docker wordt de map gekoppeld in de container van de sessie, die bij de volgende start van de sessie ermee opnieuw wordt gemaakt. Een sessie via SSH kan geen andere map opnemen, en zegt waarom.

## Hook-opdrachten

Een hook-opdracht is een shell-opdracht die op een bepaald punt in een sessie draait. In Instellingen → Toestemmingen, onder **Hook-opdrachten**, **Hook-opdracht toevoegen** kiezen, dan **Start van de sessie**, **Voor een aanroep van een hulpprogramma**, **Voor een vraag om toestemming** of **Na een aanroep van een hulpprogramma** selecteren en op **Opslaan** drukken. De standaardtime-out is 30 seconden.

![Omzeilmodus en hooks onder Instellingen → Toestemmingen](permission-settings)

De hook-opdracht krijgt de gebeurtenis als JSON op standaardinvoer, en de afsluitcode beslist:

- 0 gaat door.
- 2 blokkeert, met standaardfout als reden. Een geblokkeerde aanroep wordt geweigerd en een geblokkeerde sessiestart stopt de sessie. „Na een aanroep van een hulpprogramma” draait pas als de aanroep klaar is, dus 2 laat daar alleen het bezwaar zien.
- Al het andere, een time-out of een hook-opdracht die niet kan starten, is een mislukking. Als een bewakende hook-opdracht (Voor een aanroep van een hulpprogramma of Voor een vraag om toestemming) mislukt, vraagt de aanroep om toestemming, ook waar de modus of een toestaanregel hem zou hebben toegestaan. Andere hook-opdrachten melden de mislukking en de sessie gaat door.

> Een hook-opdracht kan een aanroep blokkeren maar nooit goedkeuren. De hook-opdrachten van een project, in `.freeloop/hooks.yaml`, draaien pas als het project wordt vertrouwd, en alleen in de vorm die toen te zien was of sindsdien is goedgekeurd.

## Een beslissing controleren en wachtende items goedkeuren

In Instellingen → Beleid beoordeelt **Zou dit worden toegestaan?** een opdracht, wijziging, leesactie, ophaalactie of MCP-hulpprogramma zonder iets uit te voeren. Een plek, een modus en een actie kiezen, de opdracht, het pad, de URL of het hulpprogramma invullen en op **Controleren** drukken om het oordeel en de reden te zien.

Een hook-opdracht, toestaanregel, omgeving, agent-voorinstelling, instelling, keuze van token-optimalisator of adres van een MCP-server die buiten de app is binnengekomen, bijvoorbeeld uit een teruggezette back-up of door bewerken met de hand, doet niets tot hij is goedgekeurd onder **Wacht op goedkeuring** in Instellingen → Toestemmingen. De hook-opdrachten, de worktree-scripts (`.freeloop/worktree.yaml`) en de controle (`.freeloop/check.yaml`) van een vertrouwd project wachten opnieuw als ze veranderen. Alleen goedkeuren wat bekend voorkomt. Weigerregels hebben geen goedkeuring nodig en gelden meteen.
