"""Live AO oracle tests. Run only with the pinned read-only toolkit on PYTHONPATH."""
import copy
import json
import shutil
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
BINDINGS = HERE.parents[1] / "pkg/app/cli/init/templates/starters/ao-kb/module/bindings"
sys.path.insert(0, str(BINDINGS))
import adapter  # noqa: E402
from adapter import PIN, TRUSTED, export, load_engine  # noqa: E402


class AdapterTests(unittest.TestCase):
    def setUp(self):
        self.scratch = tempfile.TemporaryDirectory(prefix="aokb-laneM2-adapter-", dir="/private/tmp")
        self.addCleanup(self.scratch.cleanup)
        self.root = Path(self.scratch.name)
        shutil.copytree(HERE / "account", self.root, dirs_exist_ok=True)
        self.engine, _, self.loaded, _ = load_engine()
        # The fixture pins the baseline; the suite also runs against any other release, verified or not.
        self.baseline = self.loaded["version"] == PIN["version"]
        if not self.baseline:
            self.pin_all(self.root, self.loaded["version"])

    def pin_all(self, root, version, source=None):
        for path in root.glob("**/.kb/config/manifest.json"):
            doc = json.loads(path.read_text())
            doc["siteEngine"] = {"version": version, **({"source": source} if source else {})}
            path.write_text(json.dumps(doc))

    def product_doc(self):
        path = self.root / "products/alpha/artifacts/_assets/_model/lane.yaml"
        return path, self.engine._yaml(str(path))

    def write(self, path, doc):
        import yaml
        path.write_text(yaml.safe_dump(doc, sort_keys=False))

    def test_live_export_matches_offline_intermediate(self):
        got = export(self.root, "alpha")
        if self.baseline:
            # The intermediate was captured with the baseline engine, whose standard metamodel it embeds.
            want = json.loads((HERE / "intermediate.json").read_text())
            # JSON serialisation normalises AO's tuples without changing occurrence order.
            self.assertEqual(want, json.loads(json.dumps(got, default=str)))
        self.assertEqual(got["toolkit"]["revision"], self.loaded["revision"])
        self.assertEqual(got, export(self.root, "alpha"))
        service = next(k for k in got["kinds"] if k["name"] == "service")
        self.assertIn("project_detail", service["fields"])
        self.assertIn("status", service["fields"])
        self.assertEqual(got["oracle"]["rows"]["position"]["1"]["name"], "Account first")
        self.assertEqual(got["oracle"]["rows"]["position"]["2"]["name"], "Product second")
        self.assertTrue(any(d["code"] == "ao_scalar_override" for d in got["diagnostics"]))
        self.assertFalse(any(d["severity"] == "error" for d in got["diagnostics"]))
        self.assertEqual(got["oracle"]["rows"]["service"]["S1"]["uses"], ["SHARED", "SHARED", "MISSING"])
        self.assertTrue(got["oracle"]["unresolvedEdges"])
        self.assertEqual([s["path"] for s in got["knowledgeSources"]], ["assertions/shared.md"])

    def test_multi_product_requires_explicit_selection(self):
        with self.assertRaisesRegex(ValueError, "ao_product_required.*persists selection"):
            export(self.root, None)
        with self.assertRaisesRegex(ValueError, "ao_product_invalid"):
            export(self.root, "unknown")
        orphan = self.root / "products/orphan/.kb/config"
        orphan.mkdir(parents=True)
        (orphan / "product.yaml").write_text("slug: orphan\naccount: ../..\n")
        with self.assertRaisesRegex(ValueError, "ao_product_unregistered"):
            export(self.root, "alpha")
        (orphan / "product.yaml").unlink()
        marker = self.root / "products/alpha/.kb/config/product.yaml"
        marker.write_text("slug: alpha\naccount: ../../somewhere\n")
        with self.assertRaisesRegex(ValueError, "slug/account marker"):
            export(self.root, "alpha")

    def test_mapping_overlap_names_kind_key_and_both_physical_paths(self):
        path, doc = self.product_doc()
        doc["mapped"]["account"] = {"name": "Overlaid product name"}
        self.write(path, doc)
        got = export(self.root, "alpha")
        error = next(d for d in got["diagnostics"] if d["code"] == "ao_mixed_origin_record")
        self.assertEqual(error["kind"], "map")
        self.assertEqual(error["key"], "account")
        self.assertEqual(error["paths"], ["artifacts/_assets/_model/lane.yaml", "products/alpha/artifacts/_assets/_model/lane.yaml"])
        self.assertEqual(error["address"], "/mapped/account")

    def test_filter_preserves_original_address_and_excludes_beta_collision(self):
        path = self.root / "artifacts/_assets/_model/lane.yaml"
        doc = self.engine._yaml(str(path))
        doc["users"].insert(0, {"id": "S1", "products": ["beta"]})
        self.write(path, doc)
        got = export(self.root, "alpha")
        user = next(r for r in got["records"] if r["kind"] == "user")
        self.assertEqual(user["address"], "/users/1")
        self.assertNotIn("S1", got["oracle"]["rows"]["user"])
        self.assertTrue(all("beta/" not in s["path"] for s in got["sources"]))

    def test_duplicate_ids_report_every_occurrence(self):
        path, doc = self.product_doc()
        doc["services"].append({"id": "SHARED", "name": "Duplicate shared ID"})
        self.write(path, doc)
        got = export(self.root, "alpha")
        error = next(d for d in got["diagnostics"] if d["code"] == "ao_duplicate_record")
        self.assertEqual(error["key"], "SHARED")
        self.assertEqual(len(error["occurrences"]), 2)
        self.assertNotEqual(error["occurrences"][0]["path"], error["occurrences"][1]["path"])
        self.assertIn("SHARED", error["message"])
        for occurrence in error["occurrences"]:
            self.assertIn(f'{occurrence["path"]}#{occurrence["address"]}', error["message"])

    def account_metamodel_override(self, field):
        import yaml
        path = self.root / ".kb/config/metamodel.yaml"
        doc = yaml.safe_load(path.read_text())
        doc["override"]["service"]["fields"][field] = {"type": "text"}
        path.write_text(yaml.safe_dump(doc, sort_keys=False))

    def service_fields(self):
        return next(k for k in export(self.root, "alpha")["kinds"] if k["name"] == "service")["fields"]

    def test_account_metamodel_wins_unless_the_product_owns_its_copy(self):
        # AO's site-scoped commands mirror the account's metamodel.yaml over the product copy first.
        self.account_metamodel_override("account_detail")
        self.assertIn("account_detail", self.service_fields())
        got = export(self.root, "alpha")
        self.assertTrue(any(d["code"] == "ao_config_mirror_differs" and d["path"] == "products/alpha/.kb/config/metamodel.yaml"
                            for d in got["diagnostics"]))
        # A product that owns metamodel.yaml keeps its own copy, as AO's mirror_config does.
        marker = self.root / "products/alpha/.kb/config/product.yaml"
        marker.write_text(marker.read_text() + "owns: metamodel.yaml\n")
        self.assertNotIn("account_detail", self.service_fields())
        self.assertIn("project_detail", self.service_fields())
        got = export(self.root, "alpha")
        self.assertFalse(any(d["code"] == "ao_config_mirror_differs" and d["path"].endswith("metamodel.yaml") for d in got["diagnostics"]))

    def test_overlaid_fields_are_notes_unless_required(self):
        # Alpha does not own its metamodel copy, so AO (and the adapter) resolve the account file.
        path = self.root / ".kb/config/metamodel.yaml"
        doc = self.engine._yaml(str(path))
        doc["override"]["service"]["fields"]["reads_fields"] = {"type": "text[]"}
        self.write(path, doc)
        got = export(self.root, "alpha")
        self.assertTrue(any(d["code"] == "ao_generated_field_overlay" for d in got["diagnostics"]))
        self.assertFalse(any(d["severity"] == "error" for d in got["diagnostics"]))
        doc["override"]["service"]["fields"]["reads_fields"]["required"] = True
        self.write(path, doc)
        got = export(self.root, "alpha")
        self.assertTrue(any(d["code"] == "ao_required_generated_field" for d in got["diagnostics"]))

    def test_wildcard_filter_admits_shared_account_rows(self):
        path = self.root / "artifacts/_assets/_model/lane.yaml"
        doc = self.engine._yaml(str(path))
        doc["services"][0]["products"] = ["*"]
        self.write(path, doc)
        got = export(self.root, "alpha")
        self.assertIn("SHARED", got["oracle"]["rows"]["service"])
        self.assertFalse(any(d["severity"] == "error" for d in got["diagnostics"]))

    def test_boolean_key_fails_with_a_specific_scalar_diagnostic(self):
        path, doc = self.product_doc()
        doc["services"][0]["id"] = True
        self.write(path, doc)
        got = export(self.root, "alpha")
        self.assertTrue(any(d["code"] == "ao_key_scalar_unsupported" for d in got["diagnostics"]))

    def test_repeated_scalar_children_keep_the_selected_parents_physical_address(self):
        path = self.root / "artifacts/_assets/_model/lane.yaml"
        account = self.engine._yaml(str(path))
        account["services"][0]["jobs"] = [1, 1]
        account["services"].insert(0, {"id": "HIDDEN", "products": ["beta"], "jobs": [1]})
        self.write(path, account)
        path, product = self.product_doc()
        product["services"][0]["jobs"] = [1]
        self.write(path, product)
        got = export(self.root, "alpha")
        jobs = {r["key"]: r for r in got["records"] if r["kind"] == "job"}
        self.assertEqual(jobs["SHARED.1"]["address"], "/services/1/jobs/0")
        self.assertEqual(jobs["SHARED.2"]["address"], "/services/1/jobs/1")
        self.assertEqual(jobs["S1.1"]["path"], "products/alpha/artifacts/_assets/_model/lane.yaml")
        self.assertEqual(jobs["S1.1"]["address"], "/services/0/jobs/0")
        self.assertFalse(any(d["severity"] == "error" for d in got["diagnostics"]))

    def test_child_membership_comes_from_its_selected_container(self):
        path = self.root / "artifacts/_assets/_model/lane.yaml"
        doc = self.engine._yaml(str(path))
        doc["services"][0]["jobs"][0]["products"] = ["*"]
        self.write(path, doc)
        got = export(self.root, "alpha")
        self.assertFalse(any(d["severity"] == "error" for d in got["diagnostics"]))
        self.assertEqual(got["oracle"]["rows"]["job"]["SHARED.1"]["products"], ["*"])

    def test_positional_grouped_mapping_order_is_not_faked_by_source_order(self):
        # Alpha does not own its metamodel copy, so AO (and the adapter) resolve the account file.
        path = self.root / ".kb/config/metamodel.yaml"
        project = self.engine._yaml(str(path))
        project["add"]["kinds"]["group"]["key"] = None
        self.write(path, project)
        path = self.root / "artifacts/_assets/_model/lane.yaml"
        account = self.engine._yaml(str(path))
        account["groups"] = {"account-only": [{"id": "GA", "products": ["alpha"]}]}
        self.write(path, account)
        got = export(self.root, "alpha")
        self.assertTrue(any(d["code"] == "ao_source_order_unsupported" for d in got["diagnostics"]))

    def test_unknown_toolkit_pin_fails_and_new_input_bytes_change_hash(self):
        before = export(self.root, "alpha")
        path = self.root / "products/alpha/.kb/config/metamodel.yaml"
        path.write_text(path.read_text() + "\n# metamodel edited\n")
        after = export(self.root, "alpha")
        self.assertNotEqual(before["inputs"], after["inputs"])
        manifest = self.root / "products/alpha/.kb/config/manifest.json"
        manifest.write_text('{"siteEngine":{"version":"9.0.0"}}')
        with self.assertRaisesRegex(ValueError, "ao_toolkit_pin"):
            export(self.root, "alpha")

    def test_knowledge_only_single_kb_without_site_engine_reads_no_model(self):
        shutil.rmtree(self.root / "products")
        shutil.rmtree(self.root / "artifacts")
        for name in ("manifest.json", "metamodel.yaml"):
            (self.root / ".kb/config" / name).unlink()
        (self.root / ".kb/config/vault.md").write_text('---\nschemaVersion: 8\nproductMode: single\nproducts: ["solo"]\n---\n')
        if not self.baseline:
            # A KB that pins no engine reads with the baseline, never another revision.
            with self.assertRaisesRegex(ValueError, f"pins kb-site@{PIN['version']} but the loaded reader"):
                export(self.root, None)
            return
        got = export(self.root, None)
        self.assertEqual(got["records"], [])
        self.assertIn({"path": ".kb/config/manifest.json", "hash": None}, got["inputs"])
        self.assertTrue(any(d["code"] == "ao_site_engine_absent" for d in got["diagnostics"]))
        (self.root / ".kb/config/manifest.json").write_text('{"siteEngine":{"version":"9.0.0"}}')
        with self.assertRaisesRegex(ValueError, "ao_toolkit_pin"):
            export(self.root, None)


    def test_account_and_product_manifests_pin_one_trusted_engine(self):
        account = self.root / ".kb/config/manifest.json"
        product = self.root / "products/alpha/.kb/config/manifest.json"
        account.write_text("{}")
        with self.assertRaisesRegex(ValueError, r"ao_toolkit_pin: \.kb/config/manifest\.json siteEngine must pin a kb-site release"):
            export(self.root, "alpha")
        self.pin_all(self.root, self.loaded["revision"] if self.loaded["files"] else self.loaded["version"])
        self.assertFalse(any(d["severity"] == "error" for d in export(self.root, "alpha")["diagnostics"]))
        fork = "git+https://example.com/fork"
        self.pin_all(self.root, self.loaded["version"], fork)
        with self.assertRaisesRegex(ValueError, "ao_toolkit_pin.*must pin a kb-site release version from git\\+https://github.com/atomicobject"):
            export(self.root, "alpha")
        # A source the user opted into reads as unverified, even at a version Rhizome verified from AO's repository.
        saved = adapter.SOURCES
        adapter.SOURCES = saved + (fork,)
        self.addCleanup(setattr, adapter, "SOURCES", saved)
        diagnostics = export(self.root, "alpha")["diagnostics"]
        self.assertFalse(any(d["severity"] == "error" for d in diagnostics))
        self.assertTrue(any(d["code"] == "ao_engine_unverified" for d in diagnostics))
        adapter.SOURCES = saved
        other = next((e for e in TRUSTED.values() if e["version"] != self.loaded["version"]), None)
        if other is None:
            self.skipTest("one trusted engine")
        self.pin_all(self.root, self.loaded["version"])
        account.write_text(json.dumps({"siteEngine": {"version": other["version"]}}))
        with self.assertRaisesRegex(ValueError, f"account pins kb-site@{other['version']} from \\S+ but products/alpha"):
            export(self.root, "alpha")
        product.write_text(account.read_text())
        with self.assertRaisesRegex(ValueError, f"pins kb-site@{other['version']} but the loaded reader is kb-site@{self.loaded['version']}"):
            export(self.root, "alpha")

    def test_unverified_release_is_read_with_a_reader_comparison(self):
        """Any AO release reads; only a release Rhizome lists skips the comparison with the newest verified reader."""
        got = export(self.root, "alpha")
        unverified = [d for d in got["diagnostics"] if d["code"] == "ao_engine_unverified"]
        if self.loaded["files"]:
            self.assertEqual(unverified, [])
            return
        self.assertEqual(len(unverified), 1)
        self.assertIn(unverified[0]["severity"], ("note", "warning"))
        self.assertIn(f"kb-site@{self.loaded['version']}", unverified[0]["message"])
        self.assertFalse(any(d["severity"] == "error" for d in got["diagnostics"]))

    def test_a_denied_release_is_refused(self):
        saved = dict(adapter.DENIED)
        self.addCleanup(lambda: (adapter.DENIED.clear(), adapter.DENIED.update(saved)))
        adapter.DENIED["9.0.0"] = "it drops model rows"
        self.pin_all(self.root, "9.0.0")
        with self.assertRaisesRegex(ValueError, "ao_toolkit_denied: .*kb-site@9.0.0, which is known to break Rhizome: it drops model rows"):
            export(self.root, "alpha")

    def booking_multi_flat(self, mode="multi-flat"):
        import yaml
        root = self.root / "flat"
        shutil.copytree(HERE.parent / "ao-kb/booking", root)
        (root / ".kb/config/vault.md").write_text(f"---\nschemaVersion: 8\nproductMode: {mode}\nproducts: [booking, referrals]\n---\n")
        self.pin_all(root, self.loaded["version"])
        path = root / "artifacts/_assets/_model/features.yaml"
        doc = yaml.safe_load(path.read_text())
        doc["features"][0]["products"] = ["booking"]
        doc["features"][1]["products"] = ["referrals"]
        doc["features"].append({"id": "FEAT-shared", "t": "Shared intake", "capability": "CAP-booking", "products": ["*"]})
        path.write_text(yaml.safe_dump(doc, sort_keys=False))
        return root

    def test_markerless_multi_flat_reads_the_account_as_one_shared_graph(self):
        root = self.booking_multi_flat()
        got = export(root, None)
        self.assertFalse(any(d["severity"] == "error" for d in got["diagnostics"]))
        self.assertEqual(got["context"], {"accountRoot": ".", "product": None, "productRoot": "."})
        self.assertEqual({s["compositionOrigin"] for s in got["sources"]}, {"single"})
        self.assertTrue(all(s["membership"] is None for s in got["sources"]))
        self.assertEqual(set(got["oracle"]["rows"]["feature"]), {"FEAT-book", "FEAT-cancel", "FEAT-shared"})
        features = {r["key"]: r for r in got["records"] if r["kind"] == "feature"}
        self.assertEqual(features["FEAT-shared"]["address"], "/features/2")
        self.assertIn({"from": "feature:FEAT-shared", "to": "capability:CAP-booking"},
                      [{"from": e["from"], "to": e["to"]} for e in got["oracle"]["edges"]])
        # Product filtering is the knowledge stage's; a markerless account has no product root to select.
        with self.assertRaisesRegex(ValueError, "ao_product_invalid"):
            export(root, "booking")

    def test_markerless_multi_nested_still_needs_product_roots(self):
        with self.assertRaisesRegex(ValueError, "ao_product_setup_incomplete"):
            export(self.booking_multi_flat("multi-nested"), None)


if __name__ == "__main__":
    unittest.main()
