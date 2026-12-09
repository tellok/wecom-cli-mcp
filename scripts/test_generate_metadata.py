import unittest

from generate_metadata import normalize


class SchemaReferenceTests(unittest.TestCase):
    def test_resolve_document_local_pointer(self):
        item = {"type": "object", "properties": {"id": {"type": "string"}}}
        response = {
            "properties": {
                "shapes": {"type": "array", "items": item},
                "page": {"$ref": "#/properties/shapes/items"},
            },
        }
        result = normalize({"$ref": "Slides"}, {"Slides": response})
        self.assertEqual(result["$ref"], "#/$defs/Slides")
        self.assertEqual(result["$defs"]["Slides"]["properties"]["page"], {
            "$ref": "#/$defs/Slides%23~1properties~1shapes~1items",
        })
        self.assertEqual(result["$defs"]["Slides#/properties/shapes/items"], item)

    def test_resolve_pointer_to_style_moved_into_one_of(self):
        style = {"type": "object", "properties": {"bold": {"type": "boolean"}}}
        ref = "#/properties/row/items/properties/style"
        row = {
            "properties": {"row": {"items": {"oneOf": [
                {"type": "string"},
                {"properties": {"part_style": {"$ref": ref}, "style": style}},
            ]}}},
        }
        result = normalize({"$ref": "Append"}, {"Append": row})
        self.assertEqual(result["$defs"]["Append" + ref], style)

    def test_reject_ambiguous_local_pointer(self):
        root = {
            "properties": {"style": {"$ref": "#/properties/cell/properties/style"}, "cell": {"oneOf": [
                {"properties": {"style": {"type": "object"}}},
                {"properties": {"style": {"type": "string"}}},
            ]}},
        }
        with self.assertRaisesRegex(ValueError, "resolved to 2 targets"):
            normalize(root, {})
