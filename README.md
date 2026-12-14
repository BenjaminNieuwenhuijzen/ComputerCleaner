# ComputerCleaner

Een kleine Windows-app om je computer op te ruimen. Eén los `.exe`-bestand,
geen installatie nodig.

## Wat het doet

**Snel opruimen** – verwijdert bestanden die je veilig kunt missen:

| Onderdeel | Wat er weggaat |
| --- | --- |
| Tijdelijke bestanden | Inhoud van je Temp-map, ouder dan 24 uur |
| Tijdelijke Windows-bestanden | Inhoud van `C:\Windows\Temp`, ouder dan 24 uur (administrator) |
| Browsercache | Cache van Edge, Chrome, Brave en Firefox. Wachtwoorden, geschiedenis en cookies blijven staan |
| Crashdumps en foutrapporten | Geheugendumps en Windows-foutrapporten |
| Windows Update-downloads | Al gedownloade updatebestanden (administrator, standaard uit) |
| Prullenbak | Leegt de Prullenbak (standaard uit) |

**Grote bestanden** – zoekt in een map naar de grootste bestanden, eventueel
alleen bestanden die lang niet zijn gewijzigd.

**Dubbele bestanden** – vindt bestanden met exact dezelfde inhoud, ook als ze
anders heten. Met één klik selecteer je alles behalve het nieuwste of oudste
exemplaar.

## Hoe voorzichtig is het?

- Bij *Grote bestanden* en *Dubbele bestanden* gaat alles naar de
  **Prullenbak**. Je kunt het dus terugzetten.
- *Snel opruimen* verwijdert definitief, maar alleen in de vaste mappen uit de
  tabel hierboven en pas nadat je hebt bevestigd.
- Bestanden die in gebruik zijn worden overgeslagen, niet geforceerd.
- De mappen van Windows en van geïnstalleerde programma's (`Windows`,
  `Program Files`, `ProgramData`) worden nooit doorzocht. Systeembestanden en
  OneDrive-bestanden die alleen online staan worden overgeslagen.
- `AppData`, verborgen mappen en mappen als `.git` en `node_modules` worden
  alleen doorzocht als je dat aanvinkt.
- De app stuurt niets naar internet. De interface draait in een eigen venster
  en praat alleen met de app zelf op je eigen computer.

## Gebruiken

1. Download `ComputerCleaner.exe`: op GitHub onder *Actions* → de laatste
   geslaagde *Build* → *Artifacts*. Of bouw hem zelf, zie hieronder.
2. Dubbelklik om te starten. Windows kan een SmartScreen-waarschuwing tonen
   omdat de app niet digitaal is ondertekend: kies *Meer informatie* →
   *Toch uitvoeren*.
3. Voor de mappen van Windows zelf klik je linksonder op *Opnieuw starten als
   administrator*.

Vereist Windows 10 of 11 (64-bit). Het venster gebruikt WebView2, dat
standaard bij Windows wordt geleverd. Ontbreekt het, dan opent de app in je
browser.

## Zelf bouwen

Je hebt [Go](https://go.dev/dl/) nodig.

```bash
go build -trimpath -ldflags "-H windowsgui -s -w" -o dist/ComputerCleaner.exe .
```

Vanaf Linux of macOS zet je er `GOOS=windows GOARCH=amd64` voor.

Tests draaien:

```bash
go test ./...
```

De tests werken in tijdelijke mappen en raken geen echte systeemmappen aan.
Op Windows verplaatsen ze één testbestand naar de Prullenbak.

## Opbouw

| Map | Inhoud |
| --- | --- |
| `main.go`, `window_*.go` | Opstarten en het app-venster |
| `internal/junk` | De onderdelen van *Snel opruimen* |
| `internal/scan` | Zoeken naar grote en dubbele bestanden |
| `internal/platform` | Alles wat Windows-specifiek is: mappen, schijven, Prullenbak |
| `internal/server` | De interface (`web/`) en de koppeling met de rest |

Zonder Windows kun je de interface bekijken met een oefenmap:

```bash
CC_DEV_ROOT=/pad/naar/oefenmap go run . --headless
```
