"""Writes kos_pydicom.dcm: a Key Object Selection document built with pydicom.

It is a fixture from a producer other than this library, for the KOS reader's
tests. Run with pydicom 3: python3 make_kos.py kos_pydicom.dcm
"""
import sys

from pydicom.dataset import Dataset, FileMetaDataset
from pydicom.sequence import Sequence
from pydicom.uid import ExplicitVRLittleEndian

KOS = "1.2.840.10008.5.1.4.1.1.88.59"
CT = "1.2.840.10008.5.1.4.1.1.2"
SEG = "1.2.840.10008.5.1.4.1.1.66.4"
PR = "1.2.840.10008.5.1.4.1.1.11.1"
ROOT = "1.2.826.0.1.3680043.10.511.77"


def code(value, scheme, meaning):
    c = Dataset()
    c.CodeValue = value
    c.CodingSchemeDesignator = scheme
    c.CodeMeaning = meaning
    return c


def item(rel, vt, concept=None):
    d = Dataset()
    d.RelationshipType = rel
    d.ValueType = vt
    if concept:
        d.ConceptNameCodeSequence = Sequence([code(*concept)])
    return d


def ref(cls, inst, frames=None, segments=None):
    r = Dataset()
    r.ReferencedSOPClassUID = cls
    r.ReferencedSOPInstanceUID = inst
    if frames:
        r.ReferencedFrameNumber = frames
    if segments:
        r.ReferencedSegmentNumber = segments
    return r


ds = Dataset()
ds.SpecificCharacterSet = "ISO_IR 100"
ds.SOPClassUID = KOS
ds.SOPInstanceUID = ROOT + ".1"
ds.StudyInstanceUID = ROOT + ".2"
ds.SeriesInstanceUID = ROOT + ".3"
ds.Modality = "KO"
ds.PatientName = "Test^KOS"
ds.PatientID = "KOS001"
ds.StudyDate = "20261203"
ds.StudyTime = "120000"
ds.ContentDate = "20261203"
ds.ContentTime = "120000"
ds.InstanceNumber = 1
ds.SeriesNumber = 99
ds.ValueType = "CONTAINER"
ds.ContinuityOfContent = "SEPARATE"
ds.ConceptNameCodeSequence = Sequence([code("113001", "DCM", "Rejected for Quality Reasons")])
tmpl = Dataset()
tmpl.MappingResource = "DCMR"
tmpl.TemplateIdentifier = "2010"
ds.ContentTemplateSequence = Sequence([tmpl])

content = []
m = item("HAS CONCEPT MOD", "CODE", ("113011", "DCM", "Document Title Modifier"))
m.ConceptCodeSequence = Sequence([code("111210", "DCM", "Motion blur")])
content.append(m)
obs = item("HAS OBS CONTEXT", "CODE", ("121005", "DCM", "Observer Type"))
obs.ConceptCodeSequence = Sequence([code("121006", "DCM", "Person")])
content.append(obs)
t = item("CONTAINS", "TEXT", ("113012", "DCM", "Key Object Description"))
t.TextValue = "Patient moved during the acquisition"
content.append(t)

img1 = item("CONTAINS", "IMAGE")
img1.ReferencedSOPSequence = Sequence([ref(CT, ROOT + ".10.1")])
img2 = item("CONTAINS", "IMAGE")
img2.ReferencedSOPSequence = Sequence([ref(CT, ROOT + ".10.2", frames=[2, 5])])
seg = item("CONTAINS", "IMAGE")
seg.ReferencedSOPSequence = Sequence([ref(SEG, ROOT + ".20.1", segments=[1, 3])])
comp = item("CONTAINS", "COMPOSITE")
comp.ReferencedSOPSequence = Sequence([ref(PR, ROOT + ".30.1")])
content += [img1, img2, seg, comp]
ds.ContentSequence = Sequence(content)


def series(uid, instances, ae=None, location=None):
    s = Dataset()
    s.SeriesInstanceUID = uid
    if ae:
        s.RetrieveAETitle = ae
    if location:
        s.RetrieveLocationUID = location
    s.ReferencedSOPSequence = Sequence([ref(c, i) for c, i in instances])
    return s


study = Dataset()
study.StudyInstanceUID = ROOT + ".100"
study.ReferencedSeriesSequence = Sequence([
    series(ROOT + ".110", [(CT, ROOT + ".10.1"), (CT, ROOT + ".10.2")], ae=["ARCHIVE", "BACKUP"],
           location=ROOT + ".999"),
    series(ROOT + ".120", [(SEG, ROOT + ".20.1")]),
])
study2 = Dataset()
study2.StudyInstanceUID = ROOT + ".200"
study2.ReferencedSeriesSequence = Sequence([series(ROOT + ".210", [(PR, ROOT + ".30.1")], ae="ARCHIVE")])
ds.CurrentRequestedProcedureEvidenceSequence = Sequence([study, study2])

ident = Dataset()
ident.StudyInstanceUID = ROOT + ".2"
ident.ReferencedSeriesSequence = Sequence([series(ROOT + ".4", [(KOS, ROOT + ".5")])])
ds.IdenticalDocumentsSequence = Sequence([ident])

ds.file_meta = FileMetaDataset()
ds.file_meta.MediaStorageSOPClassUID = KOS
ds.file_meta.MediaStorageSOPInstanceUID = ds.SOPInstanceUID
ds.file_meta.TransferSyntaxUID = ExplicitVRLittleEndian
ds.save_as(sys.argv[1], enforce_file_format=True)
