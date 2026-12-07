#!/usr/bin/env python3
"""Writes ne_mvt_qgs_marks.go: the QGIS style XML of the two annotation layers of a project
(ne_mvt_marks.go) — the spikes of a selection × filter result and the place names — made with QGIS's
own classes so the XML is what QGIS itself would save.

    QT_QPA_PLATFORM=offscreen python3 scripts/ne_qgs_marks_styles.py > ne_mvt_qgs_marks.go && gofmt -w ne_mvt_qgs_marks.go

Look: the page's (ne_glyph_hot.go): spikes in the accent colour, height = 2.5 + 16·rel mm; names italic =
toponym, upright = Gemeinde (bold) / KG, waters blue, summits with their height.
"""
import re
from qgis.core import *
from qgis.PyQt.QtXml import QDomDocument
from qgis.PyQt.QtGui import QColor, QFont
from qgis.PyQt.QtCore import QSizeF

app = QgsApplication([], False)
app.initQgis()
ctx = QgsReadWriteContext()
ACC, FG, BG, BLUE = "#0b5fa5", "#1f2328", "#fbfbf8", "#2f6f9f"
SPIKE_H = '2.5 + 16 * "rel"'


def xml(el_fn):
    doc = QDomDocument()
    el = el_fn(doc)
    doc.appendChild(el)
    s = doc.toString(-1)
    return re.sub(r">\s+<", "><", s).strip()


def text(size, color, italic=False, bold=False, opacity=1.0, spacing=0.0):
    f = QgsTextFormat()
    font = QFont("Arial")
    font.setItalic(italic)
    font.setBold(bold)
    font.setLetterSpacing(QFont.AbsoluteSpacing, spacing)
    f.setFont(font)
    f.setNamedStyle(("Bold " if bold else "") + ("Italic" if italic else "") or "Regular")
    f.setSize(size)
    f.setSizeUnit(QgsUnitTypes.RenderPoints)
    f.setColor(QColor(color))
    f.setOpacity(opacity)
    b = QgsTextBufferSettings()
    b.setEnabled(True)
    b.setSize(0.9)
    b.setColor(QColor(BG))
    b.setOpacity(0.85)
    f.setBuffer(b)
    return f


def pal(expr, fmt, priority, size_expr=None):
    p = QgsPalLayerSettings()
    p.fieldName = expr
    p.isExpression = True
    p.setFormat(fmt)
    p.placement = QgsPalLayerSettings.OverPoint
    p.quadOffset = QgsPalLayerSettings.QuadrantOver
    props = QgsPropertyCollection()
    props.setProperty(QgsPalLayerSettings.Priority, QgsProperty.fromExpression(priority))
    if size_expr:
        props.setProperty(QgsPalLayerSettings.Size, QgsProperty.fromExpression(size_expr))
    p.setDataDefinedProperties(props)
    return p


# ── places ──
PLACES = [
    ("Gemeinde", '"kind" = \'gemeinde\'', '"name"', text(9, FG, bold=True, opacity=0.75), None),
    ("settlement", '"kind" = \'toponym\' AND "class" = \'settlement\'', '"name"', text(8.5, FG, italic=True, opacity=0.8),
     'CASE WHEN "rank" <= 0 THEN 11.5 WHEN "rank" <= 2 THEN 9.5 ELSE 8.5 END'),
    ("summit", '"kind" = \'toponym\' AND "class" = \'summit\'', "'▴ ' || \"name\" || coalesce(' ' || \"elev\", '')", text(8, FG, italic=True, opacity=0.75), None),
    ("water, glacier", '"kind" = \'toponym\' AND "class" IN (\'water\', \'glacier\')', '"name"', text(8, BLUE, italic=True, opacity=0.9), None),
    ("range, valley, pass", '"kind" = \'toponym\' AND "class" = \'area\'', '"name"', text(8.5, FG, italic=True, opacity=0.7, spacing=1.2), None),
    ("field name (Ried)", '"kind" = \'toponym\' AND "class" = \'field\'', '"name"', text(7.5, FG, italic=True, opacity=0.5), None),
    ("KG", '"kind" = \'kg\'', '"name"', text(8, FG, opacity=0.6), None),
]


def places_tiles(doc):
    lab = QgsVectorTileBasicLabeling()
    styles = []
    for name, flt, expr, fmt, size in PLACES:
        s = QgsVectorTileBasicLabelingStyle()
        s.setStyleName(name)
        s.setLayerName("places")
        s.setGeometryType(QgsWkbTypes.PointGeometry)
        s.setMinZoomLevel(-1)
        s.setMaxZoomLevel(-1)
        s.setFilterExpression(flt)
        s.setLabelSettings(pal(expr, fmt, '10 - "rank"', size))
        styles.append(s)
    lab.setStyles(styles)
    el = doc.createElement("labeling")
    lab.writeXml(el, ctx)
    el.setAttribute("type", "basic")
    return el


# one table holds every name of the deepest level: far out only the leading ranks are printed
PLACES_THIN = ' AND "rank" <= CASE WHEN @map_scale > 400000 THEN 0 WHEN @map_scale > 150000 THEN 2 WHEN @map_scale > 70000 THEN 3 WHEN @map_scale > 30000 THEN 4 ELSE 99 END'
SPOTS_THIN = '@map_scale <= 64000 OR "rank" <= CASE WHEN @map_scale > 445000 THEN 12 WHEN @map_scale > 168000 THEN 40 ELSE 120 END'


def places_rules(thin):
    def f(doc):
        root = QgsRuleBasedLabeling.Rule(None)
        for name, flt, expr, fmt, size in PLACES:
            root.appendChild(QgsRuleBasedLabeling.Rule(pal(expr, fmt, '10 - "rank"', size), 0, 0, flt + (PLACES_THIN if thin else ""), name))
        return QgsRuleBasedLabeling(root).save(doc, ctx)
    return f


# ── spots ──
def spike():
    e = QgsEllipseSymbolLayer()
    e.setShape(QgsEllipseSymbolLayer.Triangle)
    e.setSymbolWidth(2.2)
    e.setSymbolHeight(8)
    e.setVerticalAnchorPoint(QgsMarkerSymbolLayer.Bottom)
    c = QColor(ACC)
    c.setAlpha(230)
    e.setFillColor(c)
    e.setStrokeColor(QColor(BG))
    e.setStrokeWidth(0.25)
    e.setPenJoinStyle(2)
    e.setDataDefinedProperty(QgsSymbolLayer.PropertyHeight, QgsProperty.fromExpression(SPIKE_H))
    s = QgsMarkerSymbol()
    s.changeSymbolLayer(0, e)
    return s


def spots_renderer(scaled):
    def f(doc):
        root = QgsRuleBasedRenderer.Rule(None)
        flt = '@map_scale <= "from_scale" AND @map_scale > "to_scale"' if scaled else SPOTS_THIN
        root.appendChild(QgsRuleBasedRenderer.Rule(spike(), 0, 0, flt, "where the filter matches · spike height = matching cells"))
        r = QgsRuleBasedRenderer(root)
        r.setOrderBy(QgsFeatureRequest.OrderBy([QgsFeatureRequest.OrderByClause("rank", False)]))
        r.setOrderByEnabled(True)
        return r.save(doc, ctx)
    return f


def spots_labels(scaled):
    def f(doc):
        fmt = text(8, ACC, bold=True)
        p = pal("coalesce(\"name\" || ' · ', '') || format_number(\"cells\", 0)", fmt, '10 * "rel"')
        p.quadOffset = QgsPalLayerSettings.QuadrantAbove
        p.offsetUnits = QgsUnitTypes.RenderMillimeters
        props = p.dataDefinedProperties()
        props.setProperty(QgsPalLayerSettings.OffsetXY, QgsProperty.fromExpression("array(0, -(" + SPIKE_H + " + 0.6))"))
        p.setDataDefinedProperties(props)
        root = QgsRuleBasedLabeling.Rule(None)
        flt = '@map_scale <= "from_scale" AND @map_scale > "to_scale"' if scaled else SPOTS_THIN
        root.appendChild(QgsRuleBasedLabeling.Rule(p, 0, 0, flt, "place · matching cells"))
        return QgsRuleBasedLabeling(root).save(doc, ctx)
    return f


def go(name, comment, s):
    assert "`" not in s
    return "// %s — %s\nconst %s = `%s`\n" % (name, comment, name, s)


print("// Code generated by scripts/ne_qgs_marks_styles.py (QGIS %s); DO NOT EDIT.\n" % Qgis.QGIS_VERSION.split("-")[0])
print("package main\n")
print(go("neQGSPlacesTileLabels", "vector-tile labelling of the places layer (live tiles)", xml(places_tiles)))
print(go("neQGSPlacesRuleLabels", "the same as rule-based labelling (places.geojson)", xml(places_rules(False))))
print(go("neQGSPlacesRuleLabelsThin", "the same for the archive's one level: the leading ranks far out", xml(places_rules(True))))
print(go("neQGSSpotsRenderer", "spikes of spots.geojson: the level of the map scale", xml(spots_renderer(True))))
print(go("neQGSSpotsRendererFlat", "spikes of the archive's one level", xml(spots_renderer(False))))
print(go("neQGSSpotsLabels", "name · cells over the spike (spots.geojson)", xml(spots_labels(True))))
print(go("neQGSSpotsLabelsFlat", "the same for the archive's one level", xml(spots_labels(False))))
