# Cue-Liste

Eine lokale Cue-Liste für Shows, Konzerte und Veranstaltungen. Sie läuft als einzelnes Programm auf dem PC (Windows oder Mac). Handys im selben WLAN sehen live mit, ohne Installation, einfach im Browser.

## Funktionen

- Cues mit Namen (zum Beispiel der Song), Notizen und optionaler Uhrzeit
- Der aktuelle und der nächste Cue sind immer sichtbar, auf dem PC und auf allen Handys gleichzeitig
- Der PC ist der Host und schaltet weiter. Handys sehen zu, chatten und markieren für sich
- Auto-Scroll zum aktuellen Cue
- Chat zwischen allen Geräten, mit Hinweis bei neuen Nachrichten und Anzeige, wer verbunden ist
- Cue-Listen speichern, laden, kopieren, exportieren und importieren. Alles bleibt nach einem Neustart erhalten
- Textmarker: Markierungen des Hosts sehen alle, Markierungen am Handy nur das jeweilige Handy

## Download

Fertige Programme für Windows und Mac gibt es im Reiter **Releases** (rechts auf dieser Seite). ZIP entpacken und die Anleitung in `LIESMICH.txt` lesen.

Hinweis: Die Programme sind nicht signiert. Windows zeigt deshalb beim ersten Start eine Warnung ("Trotzdem ausführen"). Auf dem Mac muss die Datei einmal freigegeben werden, die Schritte stehen in der `LIESMICH.txt`.

## Selbst bauen

Voraussetzung ist [Go](https://go.dev/dl/) ab Version 1.22.

```
go test ./...
go build -o cue-liste .
```

Für andere Systeme:

```
GOOS=windows GOARCH=amd64 go build -o cue-liste.exe .
GOOS=darwin  GOARCH=arm64 go build -o cue-liste-mac-arm .
GOOS=darwin  GOARCH=amd64 go build -o cue-liste-mac-intel .
```

Die Oberfläche (`index.html`) ist im Programm eingebettet. Es gibt keine weiteren Abhängigkeiten.

## Starten und Optionen

```
./cue-liste                 # öffnet den Browser, Host-Ansicht am PC
./cue-liste --port=8001     # anderer Port
./cue-liste --alle          # jedes Gerät im Netz darf steuern
./cue-liste --nobrowser     # Browser nicht automatisch öffnen
```

Im Fenster steht die Adresse für die Handys (`http://192.168.x.x:8000`).

## Daten

`cues.json` (aktuelle Liste) und `cuelisten.json` (alle gespeicherten Listen) liegen neben dem Programm. Diese Dateien enthalten deine Show-Daten und gehören nicht in ein öffentliches Repository.

## Sicherheit

Es gibt kein Passwort. Jedes Gerät im selben Netzwerk, das die Adresse kennt, kann mitlesen und chatten. Steuern darf nur der PC, auf dem das Programm läuft (außer mit `--alle`). Bitte nur in vertrauenswürdigen Netzwerken benutzen, nicht im offenen Gäste-WLAN.

## Lizenz

Noch nicht festgelegt.
