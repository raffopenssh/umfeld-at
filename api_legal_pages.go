// api_legal_pages.go — Impressum, Datenschutzerklärung, Lizenzen: the pages
// an Austrian website must carry (§ 5 ECG, § 25 MedienG, Art. 13 DSGVO) once
// it is publicly reachable. Public tier, tokenless, no data access.
//
// Operator name and street are stored ROT13 and decoded
// in the browser; the e-mail is never in the DOM until a human clicks
// "E-Mail anzeigen" (spam harvesters). The page is still complete for a human. Everything here must describe what the service ACTUALLY does — keep
// it in step with api.go (request log: no IP), api_ne_public.go (IP only in an
// in-memory rate-limit bucket), api_feedback.go (free-text feedback is stored
// and published; glyph-trace records — ?trace, ?run and ?deep — deleted after 24 h), ne_glyph_warm.go (shared
// links — link icon clicked: hash without q=/pn=, tile URLs, device class, copy/open counts, day — no IP/UA), accounts.go (issued keys: day counters per account, a pseudonym to the observed-layer peer with keyed tree reports), ne_glyph.go (localStorage for view prefs, no cookies; locate = Geolocation in the browser only, never sent), and
// the landing page (no third-party fonts/CSS/JS — the only cross-origin
// traffic is the glyph's live data fetches to {OBS_NAME}, §3/§4
// below). TestNoExternalAssets (api_no_external_assets_test.go) enforces
// both the no-external-asset rule and the wording that describes it.
package main

import (
	"net/http"
)

const legalStand = "Dezember 2026"

// legalPageCSS — same mono look as the docs, kept small.
const legalPageCSS = `body{font:15px/1.55 ui-monospace,SFMono-Regular,Menlo,monospace;max-width:52rem;margin:2rem auto;padding:0 1rem;color:#222;background:#fff}
h1{font-size:1.5rem;margin:.2rem 0 1rem}h2{font-size:1.05rem;margin:1.6rem 0 .4rem}
a{color:#0645ad}ul{padding-left:1.3rem}.nav{color:#666;font-size:.9rem}.muted{color:#666;font-size:.9rem}
code{background:#f3f3f3;padding:0 .2rem}button.obf-email{font:inherit;color:#0645ad;background:none;border:1px solid #0645ad;border-radius:3px;padding:0 .4rem;cursor:pointer}`

// legalObfJS — decodes .obf-name / .obf-street (ROT13) at load. The e-mail is
// NOT in the HTML or the DOM at all: it is kept as a reversed, per-position XOR'd
// byte array and only assembled into the page when a human clicks the button
// (harvesters that run JS and scrape the loaded DOM still see nothing).
const legalObfJS = `<script>(function(){var r=function(s){return s.replace(/[a-z]/gi,function(c){var k=c.charCodeAt(0),b=k<=90?65:97;return String.fromCharCode((k-b+13)%26+b)})};
document.querySelectorAll('.obf-name').forEach(function(n){n.textContent=r('Enssnry Uvpxvfpu')});
document.querySelectorAll('.obf-street').forEach(function(n){n.textContent=r('Tbyqfpuyntfgen')+String.fromCharCode(223)+r('r 23/18')});
var d=[106,98,124,4,89,110,108,114,77,117,125,127,126,93,93,100,126,115,66,90,108,38,119,73,70,110,102,124,67,93,107,104,126,76,83,102,127],k=[7,13,31,42,53];
document.querySelectorAll('.obf-email').forEach(function(b){b.addEventListener('click',function(ev){ev.preventDefault();var o='';for(var i=0;i<d.length;i++)o+=String.fromCharCode(d[i]^k[i%k.length]);
var e=o.split('').reverse().join(''),a=document.createElement('a');a.href=['ma','il','to:'].join('')+e;a.textContent=e;b.replaceWith(a)})});})();</script>`

const legalFooter = `<p class="nav"><a href="/">Startseite</a> · <a href="/impressum">Impressum</a> · <a href="/datenschutz">Datenschutz</a> · <a href="/lizenzen">Lizenzen</a></p>`

func legalPage(title, body string) string {
	return `<!DOCTYPE html><html lang="de"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<meta name="robots" content="noindex,follow"><title>` + title + ` | umfeld-at</title><style>` + legalPageCSS + `</style></head><body>` +
		`<p class="nav"><a href="/">← umfeld-at</a></p>` +
		body + legalFooter + legalObfJS + `</body></html>`
}

var impressumHTML = legalPage("Impressum", `<h1>Impressum</h1>
<p>Angaben gemäß § 25 MedienG und § 5 ECG für <strong>umfeld-at</strong> ({PUBLIC_HOST}).</p>
<p><strong>Medieninhaber, Herausgeber und Diensteanbieter:</strong><br><span class="obf-name">—</span><br><span class="obf-street">—</span><br>1150 Wien<br>Österreich</p>
<p><strong>Kontakt:</strong> E-Mail: <button type="button" class="obf-email">E-Mail anzeigen</button> · Rückmeldungen zur API auch über <a href="/api/v1/feedback?status=open">/api/v1/feedback</a></p>
<h2>Grundlegende Richtung</h2>
<p>umfeld-at ist ein nicht-kommerzielles Open-Data-Projekt. Es stellt für Österreich Kontextinformationen zu einem Punkt oder Gebiet bereit
(Gemeinde, Schutzgebiete, OSM-Umgebung, Ortsnamen, Bodenpreis-Schätzungen, Rechtsnormen je Katastralgemeinde) und ein H3-Zellen-Produkt
zur gewidmeten und beobachteten Flächennutzung samt deren Veränderung über die Zeit (<a href="/api/v1/docs/ne.md">NE cells</a>).
Es dient der Information der Öffentlichkeit und der Demonstration von Datenverarbeitungsmethoden.</p>
<h2>Keine Grundstücksdaten</h2>
<p>Dieser Dienst speichert und liefert <strong>keine Katasterdaten</strong>: keine Grundstücke, Grundstücksnummern, Einlagezahlen, Gebäudeumrisse
oder Eigentümerdaten. Alle Produkte sind nach Punkt, Rechteck, Verwaltungscode oder H3-Zelle (≈ 300 m²) geschlüsselt und enthalten
ausschließlich Statistiken, aus denen keine Objekte rekonstruierbar sind. Wer Katastergeometrie benötigt, setzt sie selbst aus den
offenen BEV-Vektorkacheln zusammen (<a href="https://github.com/raffopenssh/vtcseamless">vtcseamless / bevdirect</a>, MIT).</p>
<h2>Kein Standort-Tracking</h2>
<p>Die Standortanzeige der Karte („my position“, Telefone und Tablets) läuft vollständig im Browser: keine Übertragung, keine
Speicherung, kein Protokoll der Position auf diesem Server (siehe <a href="/datenschutz">Datenschutz</a> 2.6).</p>
<h2>Haftungsausschluss</h2>
<p>Die Inhalte wurden mit größtmöglicher Sorgfalt erstellt; für Richtigkeit, Vollständigkeit und Aktualität wird keine Gewähr übernommen.
Bodenpreise sind <em>Modellschätzungen</em>, keine amtlichen Bewertungen. Flächennutzungs- und Veränderungswerte sind statistische
Ableitungen aus offenen Daten und ersetzen keine Auskunft aus Kataster, Grundbuch oder Flächenwidmungsplan. Die Nutzung erfolgt auf eigene Gefahr.
Für Inhalte externer Links sind ausschließlich deren Betreiber verantwortlich. Der Dienst befindet sich im Stadium „alpha“; Verfügbarkeit und
Schnittstellen können sich ändern.</p>
<p>Dieser Dienst wird nicht vom BEV, von Statistik Austria, der AMA, dem BML, der EEA, UNEP-WCMC, OpenStreetMap oder dem Bundeskanzleramt
betrieben und ist mit diesen nicht verbunden; eine Billigung durch diese Stellen wird nicht behauptet.</p>
<h2>Urheberrecht, Open Source &amp; Lizenzen</h2>
<p>Der Quellcode ist <a href="https://opensource.org/licenses/MIT">MIT</a>-lizenziert und öffentlich (<a href="https://github.com/raffopenssh/umfeld-at">Repository</a>);
die Katasterzusammensetzung <a href="https://github.com/raffopenssh/vtcseamless">vtcseamless / bevdirect</a> und die
Referenzimplementierung der Zellstatistik (<code>ne_cells</code>, in <a href="https://github.com/raffopenssh/vtcseamless-py">vtcseamless-py</a>)
sind öffentlich. Eigene Texte, Grafiken und abgeleitete
Daten (NE-Zellen, Veränderungssignal, Modellwerte) stehen unter <a href="https://creativecommons.org/licenses/by/4.0/">CC BY 4.0</a>
(Namensnennung: „umfeld-at“) – soweit die jeweilige Quelle nichts Strengeres verlangt (GADM Österreich: CC BY-SA 2.0, Weitergabe unter gleichen Bedingungen; OSM: ODbL). Alle verwendeten Datenquellen mit ihren Lizenzen und Pflichten: <a href="/lizenzen">Lizenzen</a>
(maschinenlesbar <a href="/api/v1/license?format=json">/api/v1/license?format=json</a>).</p>
<p class="muted">Stand: `+legalStand+`</p>`)

var datenschutzHTML = legalPage("Datenschutzerklärung", `<h1>Datenschutzerklärung</h1>
<h2>1. Verantwortlicher</h2>
<p><span class="obf-name">—</span><br><span class="obf-street">—</span><br>1150 Wien, Österreich<br>E-Mail: <button type="button" class="obf-email">E-Mail anzeigen</button></p>
<h2>2. Was dieser Dienst verarbeitet</h2>
<h3>2.1 Zugriffe (Server-Log)</h3>
<p>Bei jedem Aufruf wird ein Protokolleintrag mit Methode, aufgerufener Adresse samt Parametern (z.&nbsp;B. Koordinaten oder Gebietscode),
Antwortstatus, Antwortdauer, Antwortgröße und der Browser-Familie (z.&nbsp;B. „Firefox“, „curl“) geschrieben.
<strong>Die IP-Adresse wird nicht protokolliert.</strong> <strong>Suchbegriffe werden nicht protokolliert:</strong> bei allen Suchadressen
(Adress-, Orts-, Namens- und Koordinatensuche, z.&nbsp;B. <code>/api/v1/addresses/search</code>, <code>/api/v1/find</code>) steht nur der Pfad ohne Parameter
im Protokoll; der eingegebene Text wird nirgends gespeichert, und die Antworten sind als nicht zwischenspeicherbar gekennzeichnet.
Die Namenssuche über OpenStreetMap (<code>/api/v1/search/address_osm</code>) reicht den Suchbegriff an den Nominatim-Dienst weiter. Die Protokolle werden im Systemjournal des Servers gehalten und automatisch verdrängt
(in der Regel nach wenigen Tagen). Rechtsgrundlage: Art. 6 Abs. 1 lit. f DSGVO (Betrieb, Fehleranalyse, Missbrauchsabwehr).</p>
<h3>2.2 Ratenbegrenzung</h3>
<p>Zur Missbrauchsabwehr und zur fairen Verteilung der Bandbreite wird die IP-Adresse des Aufrufers (bei IPv6 nur das /64-Präfix) kurzzeitig
<em>nur im Arbeitsspeicher</em> einem Zählwerk zugeordnet (Anzahl der Anfragen, übertragene Datenmenge, Rechenzeit) und nach
wenigen Minuten Inaktivität verworfen – bei ausgeschöpftem Kontingent erst, sobald es wieder aufgefüllt ist (höchstens einige Stunden). Sie wird nicht gespeichert, nicht protokolliert und nicht weitergegeben.
Rechtsgrundlage: Art. 6 Abs. 1 lit. f DSGVO.</p>
<h3>2.3 Feedback</h3>
<p>Über <code>/api/v1/feedback</code> können Nutzer:innen und automatisierte Agenten freiwillig Rückmeldungen senden (Kategorie, Titel, Text,
optional Name des sendenden Programms). Diese Einträge werden dauerhaft gespeichert und sind <strong>öffentlich abrufbar</strong>.
Bitte tragen Sie dort keine personenbezogenen Daten ein. Einträge mit Grundstücksnummern, Einlagezahlen oder Grundbuchsangaben werden nicht gespeichert (Antwort 400, bitte ohne diese Angaben neu senden). Rechtsgrundlage: Art. 6 Abs. 1 lit. a DSGVO (Einwilligung durch Absenden);
Löschung auf Anfrage per E-Mail. Ausnahme: technische Diagnoseprotokolle der Karte, die nur mit dem Zusatz <code>?trace</code> bzw. <code>?run</code> (Lade- und Bedienprotokoll: Berührungs- und Klickpositionen, Zustand der Karte, Geräteeigenschaften wie Bildschirmgröße und Grafikprozessor) oder
<code>?deep</code> (Darstellungs-Diagnose: gewählte Schalter, Klickpositionen in der Karte, Zustand der Kartenelemente; gesendet erst
mit „send“ oder beim Verlassen der Seite) in der Adresse entstehen; mit <code>?run</code> steuert die Karte einen Prüflauf selbst (Ansicht, Vollbild, Darstellungs-Schalter), bittet um Wischen und Zoomen und merkt sich Fortschritt und letzten Protokollstand im <code>localStorage</code> (<code>neg-run</code>, <code>neg-trace</code> bzw. <code>neg-trace:&lt;Lauf&gt;</code>, <code>neg-gpu</code>), um nach einem Absturz des Browsers fortzusetzen und das Protokoll der abgestürzten Sitzung nachzusenden (Betriebs-Diagnose, ohne IP; mit Browserkennung und der geöffneten Kartenansicht), sind nicht öffentlich abrufbar und werden nach 24 Stunden automatisch gelöscht. Ebenso
technisch: das Antippen des Link-Symbols in der Karte („link copied“) meldet die geteilte Ansicht und ihre Kachelliste, damit der
Link nach einem Neustart schnell bleibt – ohne IP und ohne Personendaten, Details unter Punkt 3.</p>
<p><strong>Notizen zu Orten.</strong> Zu einem Ortsnamen oder einer Stelle in der Karte können Sie freiwillig einen kurzen Text vorschlagen
(<code>/api/v1/notes</code>). Gespeichert werden Text, Quellenangaben (ein neu genanntes Werk kommt mit der Notiz in das öffentliche Quellenverzeichnis; Korrekturen daran werden ebenso behandelt wie Notizen), der Ort, der Tag und der Prüfwert (Hash) einer zufälligen Quittung –
<strong>keine IP-Adresse, keine Browserkennung, keine Uhrzeit, keine Kennung Ihres Geräts</strong>; der Text erscheint in keinem Protokoll.
Ein Mensch liest jeden Vorschlag; erst nach Freigabe ist er öffentlich abrufbar (CC BY 4.0). Abgelehnte, zurückgezogene und 90 Tage ungeprüfte
Vorschläge werden gelöscht. Die Quittung samt Text (<code>neg-nb</code>) und noch nicht gesendete Vorschläge (<code>neg-nq</code>) liegen nur im
<code>localStorage</code> Ihres Browsers; damit können Sie eine Notiz jederzeit selbst zurücknehmen („take back“), auch nach der Veröffentlichung.
Eine Korrektur wird als neue Fassung derselben Notiz gespeichert; öffentlich abrufbar ist nur die aktuelle, dazu Nummer, Datum und Anlass der Fassungen. Ältere Fassungen
sieht nur der Betreiber; „take back“ löscht alle Fassungen, die auf Ihrer Einsendung beruhen.
Wer mit einem ausgegebenen Zugangsschlüssel sendet, dessen Notiz wird mit dem Pseudonym des Kontos verknüpft (nicht öffentlich); ein kostenloser Schlüssel
hinterlässt nichts. Bitte keine personenbezogenen Daten eintragen. Rechtsgrundlage: Art. 6 Abs. 1 lit. a DSGVO (Einwilligung durch Absenden).</p>
<h3>2.4 Peer-Beiträge</h3>
<p>Partnerdienste (<code>{OBS_NAME}</code>, <code>{MAP_NAME}</code>, <code>{SUB_NAME}</code>) liefern mit Zugangsschlüsseln
aggregierte Zellstatistiken an. Diese enthalten keine personenbezogenen Daten; gespeichert wird der Name des Partnerdienstes, nicht die Person.</p>
<h3>2.5 Was nicht verarbeitet wird</h3>
<p>Keine Registrierung, keine Benutzerkonten, keine Eigentümer- oder Grundstücksdaten.
Koordinaten, die Sie in der Karte oder per API abfragen, werden beantwortet und erscheinen nur im Zugriffsprotokoll nach 2.1.</p>
<h3>2.6 Eigener Standort in der Karte</h3>
<p>Die Karte hat auf Telefonen und Tablets eine Schaltfläche „my position“. Erst wenn Sie diese antippen, fragt Ihr Browser die
Standortfreigabe ab (Geolocation-API des Geräts); ohne Antippen findet keine Standortabfrage statt. Die Position wird
<strong>ausschließlich im Browser</strong> als pulsierender Punkt gezeichnet und weder an diesen Server noch an Partnerdienste
übertragen, nicht im <code>localStorage</code> abgelegt und nicht in die Liste der letzten Suchen aufgenommen. Der Server erhält nur
die üblichen Kachelabrufe des sichtbaren Ausschnitts (2.1), wie bei jedem Verschieben der Karte. Ein zweites Antippen zoomt auf die
Position und setzt sie als Punkt der Ansicht – erst dann steht sie wie eine gesuchte Adresse als <code>pt=</code> in der Adresszeile
und damit in einem von Ihnen geteilten Link. Der gesetzte Punkt wandert mit Ihnen mit. Auch dann wird <strong>keine Koordinate übertragen</strong>: In welcher Katastralgemeinde der Punkt liegt, ermittelt die Karte im Browser – sie lädt dafür nur die Umrisse der in Frage kommenden Katastralgemeinden anhand ihrer Nummer (wie bei einer Suche nach diesen Gemeinden) und prüft den Punkt lokal. Die Meldung geteilter Ansichten (3.) entfällt, solange die Standortabfrage läuft, und für jeden Link, der eine so gesetzte Position enthält – auch wenn ihn später jemand anderer öffnet oder weiterteilt; der Server weist eine solche Meldung zusätzlich ab. Ihre Position steht damit nur in dem Link, den Sie selbst weitergeben. Mit dem zweiten Antippen liest die Karte außerdem die Ausrichtung des Geräts (Kompass / Lagesensor des Browsers; auf iOS nach dessen eigener Freigabe) und zeichnet, wohin das Telefon zeigt – ebenfalls nur im Browser, die Richtung wird weder übertragen noch gespeichert und steht in keinem Link. Zugleich schaltet sie die Bäume in Höhenfarben ein und hebt den Baum hervor, auf den das Telefon zeigt („in sight“); auch das wird allein im Browser aus den bereits geladenen Baumdaten, der Position und der Richtung berechnet. Ein Link mit dem Zusatz <code>;sight</code> bewirkt nur, dass schon das erste Antippen beide Schritte ausführt – ohne Ihr Antippen fragt auch ein solcher Link keinen Standort ab. Ein drittes Antippen beendet Standortabfrage und Kompass und entfernt den Punkt wieder. Ein in
den Hintergrund gewechselter Tab beendet die Abfrage ebenfalls, solange die Position nicht als Punkt gesetzt ist; kehren Sie innerhalb von 30 Minuten zurück, wird sie ohne weiteres Antippen fortgesetzt. Braucht das Gerät nach dem Antippen länger für eine genaue Position, zeigt die Karte zunächst eine grobe Position des Browsers und fragt bis zu zwei Minuten weiter; war der Standort am Gerät ausgeschaltet, fragt sie den Browser nach diesem Antippen noch bis zu drei Minuten lang erneut, damit das Einschalten ohne weiteres Antippen genügt – auch das geschieht nur zwischen Seite und Browser, nichts davon wird übertragen. Solange die Abfrage läuft, hält die Seite den Bildschirm wach (Wake-Lock des Browsers, sofern vorhanden).</p>
<h2>3. Cookies und lokale Speicherung</h2>
<p>Diese Website verwendet <strong>keine Cookies</strong> und keine Tracking- oder Analysedienste. Die interaktive Karte merkt sich
Anzeige-Einstellungen (ein-/ausgeblendete Ebenen, Vollauflösung, die letzten zwölf Suchen und Kartenausschnitte) im <code>localStorage</code> Ihres Browsers;
diese Werte verlassen Ihr Gerät nicht und können Sie jederzeit über die Browser-Einstellungen löschen. Laden Sie über die Büroklammer im Suchfeld
einen eigenen Umriss hoch (GeoJSON, KML, GPX, Shapefile …), wird daraus nur die Umrissgeometrie samt Name gespeichert – verschlüsselt, mit einem
zufälligen Zugangscode, den ausschließlich Ihr Browser kennt (<code>localStorage</code>-Schlüssel <code>neg-up</code>); die Originaldatei wird nicht aufbewahrt.
Andere sehen den Umriss nur, wenn Sie über das Link-Symbol einen Freigabe-Link erzeugen; die Freigabe lässt sich in der Karte beenden, der Upload dort
löschen, und er verfällt 30 Tage nach der letzten Nutzung von selbst. Koordinaten oder Kartenlinks, die Sie ins Suchfeld eingeben, wertet der Server aus,
ohne sie zu speichern; bei Kurzlinks (Google Maps, Apple Karten, OpenStreetMap) fragt der Server beim jeweiligen Anbieter einmalig das Linkziel ab –
der Anbieter sieht dabei den Kurzlink und die Adresse unseres Servers, nicht Ihre. Geteilte Ansichten stehen als
Parameter in der Adresszeile (<code>#q=…</code>). Wenn Sie in der Karte das Link-Symbol antippen („link copied“), meldet die Karte
einmalig die geteilte Ansicht (ohne Suchbegriff und Ortsnamen) und die Liste der dafür geladenen Kartenkacheln an den Server; wird
ein so geteilter Link direkt geöffnet, ergänzt die Karte einmalig die Kachelliste für die Geräteklasse und zählt die Öffnung. Damit
kann der Server geteilte Ansichten nach einem Neustart vorab berechnen, sodass der Link schnell bleibt. Nur geteilte Links werden
gespeichert; das Öffnen einer nicht geteilten Ansicht hinterlässt nichts. Ansichten mit Ihrer eigenen Position (2.6) werden weder gemeldet noch gespeichert. Gespeichert werden nur Ansicht, Kachelliste, Geräteklasse
(„Desktop“/„Touch“), Anzahl der Kopien und Öffnungen und der Tag der letzten – keine IP-Adresse, kein Browser, keine Bildschirmgröße,
keine Uhrzeit; Einträge ohne Kopie oder Öffnung seit 30 Tagen werden verworfen. Rechtsgrundlage: Art. 6 Abs. 1 lit. f DSGVO (Betrieb).</p>
<p>Baummeldungen per E-Mail (nur nach eigener Anmeldung mit einem von uns vergebenen Schlüssel, Betreff <code>subscribe …</code>):
Ihre Nachricht wird vom Hosting-Dienst (siehe 5) zugestellt und automatisch ausgelesen. Verarbeitet werden Absenderadresse, Betreff,
Nachrichten-Kennung und die angehängte KML-/KMZ-/CSV-Datei. Geänderte Zeilen gehen als Baummeldung (Koordinaten, Art, Höhe,
Durchmesser, Zustand, optional Notiz) an {OBS_NAME} – ohne Ihre Adresse, mit einer aus dem Schlüssel abgeleiteten Kennung
(<code>reporter</code>), über die alle Meldungen desselben Schlüssels zusammengefasst und zurückgezogen werden können; dort sind sie
dauerhaft gespeichert und öffentlich abrufbar. Die Nachricht samt Anhang wird gelöscht, sobald die Antwort (Empfangsbestätigung im
selben Gesprächsfaden) versendet ist, in der Regel nach Sekunden, spätestens nach 6 Stunden. Dauerhaft gespeichert wird hier nur ein
<strong>Schlüssel-Hash Ihrer Adresse</strong> (HMAC-SHA-256, nicht die Adresse selbst) mit dem Namen des Schlüssels und dem Tag der
Anmeldung sowie Tageszähler (Anzahl Meldungen und Antworten). Mit dem Betreff <code>stop</code> wird auch dieser Eintrag gelöscht.
Nachrichten unbekannter Absender werden ungelesen verworfen und nicht beantwortet. Rechtsgrundlage: Art. 6 Abs. 1 lit. a DSGVO
(Einwilligung durch Anmeldung, jederzeit widerrufbar).</p>
<p><strong>Kostenloser Schlüssel:</strong> Wer das Demo-Kontingent ausschöpft, kann sich mit einem Klick (Export-Menü der Karte,
Hinweis in der Karte oder <code>POST /api/v1/key</code>) einen kostenlosen Schlüssel ausstellen lassen – ohne Anmeldung, ohne E-Mail-Adresse.
<strong>Zu diesem Schlüssel wird auf dem Server nichts gespeichert:</strong> Er besteht aus dem Ausstellungstag, einer Zufallszahl und einer
Prüfsumme und weist sich damit selbst aus; es gibt keine Liste ausgestellter Schlüssel, kein Konto, keine Zuordnung zu einer Person, einem Gerät
oder einer IP-Adresse und keine Aufzeichnung dessen, was mit ihm abgerufen wurde. Solange er benutzt wird, führt der Server für ihn – wie für
anonyme Aufrufe (2.2) – ein Zählwerk nur im Arbeitsspeicher. Der Schlüssel liegt ausschließlich in Ihrem Browser (<code>localStorage</code>,
<code>ne.key</code>; „remove“ im Export-Menü löscht ihn). <strong>Links, Tabellenformeln, Kachel-Adressen und Projektdateien enthalten den
Schlüssel nicht</strong>, sondern eine daraus abgeleitete, befristete <strong>Link-Kennung</strong> (<code>lt=…</code>), die nur für die eine Tabelle,
das eine Gebiet oder den einen Download gilt, aus der sich der Schlüssel nicht zurückrechnen lässt und zu der ebenfalls nichts gespeichert wird
(sie wird über <code>POST /api/v1/token</code> erzeugt; der Schlüssel reist dabei nur als Kopfzeile). Wer eine solche Adresse oder Datei
weitergibt, lässt deren Abrufe auf das eigene Kontingent zählen – zum Teilen dient der Link der Ansicht (Kettensymbol), der weder Schlüssel
noch Kennung enthält. Der Server zählt je Link-Kennung und Tag, von wie vielen verschiedenen Netzadressen sie benutzt wurde (nur im
Arbeitsspeicher, als nicht umkehrbare Kurzwerte, höchstens 64, täglich verworfen). Die Karte sendet den Schlüssel mit
ihren eigenen Abrufen erst, nachdem in diesem Tab das Demo-Kontingent erreicht wurde (Merker im <code>sessionStorage</code>, <code>ne.keyed</code>).
Schlüssel und Link-Kennungen erscheinen nie im Protokoll. Er verliert nach etwa einem Jahr seine Gültigkeit.</p>
<p><strong>Schlüsselinhaber (Konto):</strong> Die Nutzung ist ohne Schlüssel und anonym möglich. Wer von uns einen Schlüssel erhalten
hat (im Export-Menü der Karte eingetragen oder über einen Aktivierungslink übernommen – der Schlüssel steht dabei im
Adressteil nach <code>#</code>, der an keinen Server gesendet wird – und nur im <code>localStorage</code> Ihres Browsers
gespeichert, <code>ne.key</code>; Leeren des Feldes entfernt ihn; oder als E-Mail-Schlüssel), nutzt den
Dienst unter dem Konto dieses Schlüssels: Wir speichern je Konto und Tag Zählwerte (Anzahl und Art der Exporte, wie viele davon
über Link-Kennungen kamen, die größte Zahl verschiedener Netzadressen, von denen eine einzelne Link-Kennung an diesem Tag benutzt wurde
– nur diese Zahl –, übertragene Datenmenge, Anzahl weitergereichter Baummeldungen) bis zu 800 Tage – keine IP-Adresse, keine Inhalte, keine abgefragten Orte. Ist im
Browser ein Schlüssel eingetragen, sendet die Karte ihn mit Baummeldungen an diesen Server; an {OBS_NAME} geht dann zusätzlich
zur Kennung <code>reporter</code> nur ein gleichbleibendes <strong>Pseudonym des Kontos</strong> (HMAC-SHA-256, weder Schlüssel
noch Name noch Adresse), von dem dort ein gesalzener Hash gespeichert wird; frühere Meldungen derselben Kennung werden dabei
demselben Konto zugerechnet. Fragt ein angeschlossener Dienst mit Ihrem Schlüssel amtliche Kundmachungen zu einem Gebiet ab, erhält der Partnerdienst, der sie führt, dasselbe Pseudonym und ein auf 0,01° vergrößertes Rechteck um das Gebiet – nicht den Schlüssel, nicht den Umriss; gezählt wird nur die Abfrage. Abrufbar sind darüber ausschließlich Zählwerte. Zweck: Abrechnung gegenüber dem Schlüsselinhaber;
Rechtsgrundlage: Art. 6 Abs. 1 lit. b DSGVO (Vertrag) bzw. lit. f (Abrechnung). Auf Anfrage oder bei Rückgabe des Schlüssels wird
die Zuordnung gelöscht; die Meldungen selbst bleiben anonym bestehen.</p>
<p>Wenn Sie in der Karte einen Baum melden, benennen, vermessen oder einen fehlenden Baum ergänzen (Baumkarte; langes Drücken auf die
Karte), erzeugt der Browser einmalig eine zufällige Kennung (<code>localStorage</code>-Schlüssel <code>neg-rep</code>) und sendet sie
als <code>reporter</code> mit der Meldung. Die Meldung (Koordinaten des Baums, Art, Höhe, Durchmesser, Messzeitpunkt, optional eine Notiz)
geht über diesen Server (<code>/api/v1/trees/report</code>), der sie unverändert und <strong>ohne Ihre IP-Adresse</strong> an {OBS_NAME}
weiterreicht (siehe 4) und sie selbst nicht dauerhaft speichert (nur die Antwort von {OBS_NAME} bleibt bis zu 24 Stunden im Arbeitsspeicher, damit eine bei schwachem Empfang wiederholte Meldung nicht doppelt gezählt wird); dort wird sie dauerhaft gespeichert und ist <strong>öffentlich abrufbar</strong>,
als Beitrag dieses Dienstes gekennzeichnet. Die Kennung dient nur dazu, Meldungen derselben Quelle zusammenzufassen und eigene
Meldungen zurückziehen zu können; sie enthält keine Geräte- oder Personendaten. Welche Bäume Sie gemeldet oder ergänzt haben, die
zuletzt gewählten Arten und die Messmethode merkt sich nur Ihr Browser (<code>neg-tr</code>, <code>neg-sp</code>, <code>neg-tm</code>,
<code>neg-trh</code>). Meldungen, die noch nicht gesendet werden konnten (kein oder schwacher Empfang), warten ebenfalls nur in Ihrem Browser (<code>neg-ob</code>), bis sie zugestellt sind – längstens sieben Tage; alles lässt sich wie jeder <code>localStorage</code>-Eintrag löschen. Ein „Offline-Gebiet“ (Menü neben dem Link-Symbol) hält Karte, Luftbild und Bäume eines gewählten Ausschnitts ausschließlich im Arbeitsspeicher des geöffneten Tabs – nichts wird auf dem Gerät gespeichert oder installiert, mit dem Schließen oder Neuladen des Tabs ist es weg. Dem Server wird dabei einmal je gewähltem Gebiet nur dessen Breite und Höhe in Metern mitgeteilt (nicht die Lage), um die Nutzung wie einen Export zu zählen; die Kacheln selbst sind gewöhnliche Abrufe wie beim Betrachten der Karte.</p>
<h2>4. Drittanbieter</h2>
<p>Die Seiten laden <strong>keine Ressourcen von Drittanbietern</strong>: keine externen Schriften (nur die Systemschriften Ihres Geräts),
keine externen Stylesheets, Skripte oder Bilder; Kartenkacheln Dritter nur auf Ihre Wahl (Luftbild, unten). Die Flächennutzungs- und Förderdaten der Karte liefert ausschließlich dieser Server.</p>
<p><strong>Ausnahme – Partnerdienst {OBS_NAME}:</strong> Die interaktive Karte ruft die <em>beobachtete</em> Landschaft (LiDAR/Satellit:
Bodenbedeckung, Baumkronen, Gebäudestrukturen) live vom Partnerdienst <code>{OBS_NAME}</code> (<code>{OBS_WEB}</code>) ab – beim Berühren einer Zelle,
beim Auswählen einer Katastralgemeinde und bei eingeschalteter Baumebene. Dabei erhält dieser Dienst Ihre IP-Adresse und den angefragten
Kartenausschnitt (keine Cookies, keine Zugangsdaten; <code>credentials: omit</code>); beim Melden eines Baums zusätzlich die Kennung nach 3.
{OBS_NAME} wird vom selben Betreiber auf derselben Hosting-Plattform (5.) geführt; für ihn gilt dessen eigene Datenschutzerklärung.
Die Förderdaten ({SUB_NAME}) holt hingegen <em>unser Server</em> ab; Ihr Browser kontaktiert diesen Dienst nicht.</p>
<p><strong>Ausnahme – Luftbild (basemap.at):</strong> Nur wenn die Foto-Ebene der Karte eingeschaltet ist – durch Sie (Erdkugel-Symbol), durch einen Link mit <code>;ortho</code>
oder durch den Baumfinder (er zeigt die Bäume über dem Luftbild; er startet nur mit Ihrem Tippen auf das Standort-Symbol,
auch wenn Sie einem Link mit <code>;sight</code> gefolgt sind – der Link allein lädt kein Luftbild) –,
lädt Ihr Browser Orthofoto-Kacheln direkt von <code>mapsneu.wien.gv.at</code> (basemap.at, betrieben von der Stadt Wien für geoland.at,
Lizenz CC BY 4.0). Dabei erhält dieser Dienst Ihre IP-Adresse und die Kachelkoordinaten des Kartenausschnitts (keine Cookies, keine
Zugangsdaten; <code>credentials: omit</code>). Solange die Ebene aus ist, wird basemap.at nicht kontaktiert (im Baumfinder: Erdkugel-Symbol antippen); unser Server leitet die Kacheln
weder weiter noch speichert er sie. Es gilt die Datenschutzerklärung von basemap.at / Stadt Wien.</p>
<p>Verlinkte Seiten (github.com, exe.dev, creativecommons.org, Datenquellen unter <a href="/lizenzen">Lizenzen</a>) werden erst bei Klick
aufgerufen und unterliegen ihren eigenen Datenschutzerklärungen.</p>
<h2>5. Hosting</h2>
<p>Der Dienst wird bei exe.dev (Bold Software, Inc., USA) gehostet; die Server befinden sich in den USA. Der Hosting-Anbieter betreibt den
HTTPS-Zugang (Proxy) und kann dabei nach eigenen Richtlinien Verbindungsdaten verarbeiten. Die Datenübermittlung in die USA erfolgt auf Grundlage
von Art. 49 Abs. 1 lit. a DSGVO (Einwilligung durch Nutzung) bzw. Art. 49 Abs. 1 lit. b DSGVO (Erfüllung des Nutzungsvertrags).
Weitere Informationen: <a href="https://exe.dev/privacy">exe.dev Privacy Notice</a>.</p>
<h2>6. Ihre Rechte</h2>
<ul><li>Auskunft (Art. 15 DSGVO)</li><li>Berichtigung (Art. 16)</li><li>Löschung (Art. 17)</li><li>Einschränkung der Verarbeitung (Art. 18)</li>
<li>Datenübertragbarkeit (Art. 20)</li><li>Widerspruch (Art. 21)</li></ul>
<p>Zur Ausübung dieser Rechte genügt eine E-Mail an die oben genannte Adresse. Da keine IP-Adressen und keine Benutzerkonten gespeichert werden,
können Zugriffe in der Regel keiner Person zugeordnet werden; betroffen sind praktisch nur Feedback-Einträge und – für Inhaber eines
von uns vergebenen Schlüssels – die Zählwerte des Kontos (Punkt 3).</p>
<h2>7. Beschwerderecht</h2>
<p>Österreichische Datenschutzbehörde, Barichgasse 40–42, 1030 Wien, <a href="https://www.dsb.gv.at/">www.dsb.gv.at</a>.</p>
<h2>8. Open Source</h2>
<p>Der Quellcode ist MIT-lizenziert und öffentlich (<a href="https://github.com/raffopenssh/umfeld-at">Repository</a>); Datenquellen und Lizenzen unter <a href="/lizenzen">Lizenzen</a>, Betreiberangaben im
<a href="/impressum">Impressum</a>.</p>
<p class="muted">Stand: `+legalStand+`</p>`)

// handleLegalPages — /impressum, /datenschutz (+ English aliases) and
// /lizenzen → the existing licence page.
func handleLegalPages(mux *http.ServeMux) {
	page := func(html string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "public, max-age=3600")
			_, _ = w.Write([]byte(peerText(html)))
		}
	}
	mux.HandleFunc("/impressum", page(impressumHTML))
	mux.HandleFunc("/imprint", page(impressumHTML))
	mux.HandleFunc("/datenschutz", page(datenschutzHTML))
	mux.HandleFunc("/privacy", page(datenschutzHTML))
	lic := func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/api/v1/license?format=html", http.StatusFound)
	}
	mux.HandleFunc("/lizenzen", lic)
	mux.HandleFunc("/licenses", lic)
	mux.HandleFunc("/license", lic)
}

// legalPaths — the public allow-list entries for the pages above.
var legalPaths = []string{"/impressum", "/imprint", "/datenschutz", "/privacy", "/lizenzen", "/licenses", "/license"}

func init() {
	for _, p := range legalPaths {
		publicExactPaths[p] = true
	}
}
