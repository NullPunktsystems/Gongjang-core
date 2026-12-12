package bom

import (
	"strings"
	"testing"
)

func TestGenerateBOMVendorRollupAndFasteners(t *testing.T) {
	spec := AssemblySpec{
		AssemblyID:       "chassis-01",
		Name:             "Main Chassis Assembly",
		PartNumberPrefix: "GJ-CH",
		Revision:         "B",
		DefaultMaterial:  "AL 7075-T651 AMS 4078",
		Children: []BOMItem{
			{
				PartNumber: "GJ-CH-101", Description: "LEFT RAIL", QuantityPerAssy: 2,
				MakeOrBuy: "MAKE", FinishedMassKg: 12.5, RawStockMassKg: 50.0, UnitCostUSD: 420,
			},
			{
				PartNumber: "GJ-CH-201", Description: "ACTUATOR PACK", QuantityPerAssy: 1,
				MakeOrBuy: "BUY", Vendor: "ACME-MOTION", FinishedMassKg: 4.0, RawStockMassKg: 4.0, UnitCostUSD: 1250,
			},
		},
	}
	joints := []FastenerJointInput{
		{JointID: "J1", Location: "MAIN SPAR", ShearLoadN: 14000, TensionLoadN: 1500, StackupThickM: 0.010, MinSheetThickM: 0.004, SheetMaterial: "AL 7075-T651", Quantity: 24},
		{JointID: "J2", Location: "ACCESS COVER", ShearLoadN: 2000, StackupThickM: 0.004, MinSheetThickM: 0.002, SheetMaterial: "AL 2024-T3", BlindAccess: true, FlushRequired: true, Quantity: 16},
	}

	pb := Generate(spec, joints)
	if len(pb.Items) != 3 || pb.TotalFasteners != 40 {
		t.Fatalf("unexpected BOM counts: items=%d fasteners=%d", len(pb.Items), pb.TotalFasteners)
	}
	if pb.TotalMassKg != 29.0 || pb.TotalCostUSD != 2090.0 {
		t.Fatalf("unexpected rollups: mass=%g cost=%g", pb.TotalMassKg, pb.TotalCostUSD)
	}
	if pb.Fasteners[1].Family != "CHERRYMAX" {
		t.Fatalf("expected blind fastener CHERRYMAX, got %s", pb.Fasteners[1].Family)
	}
	vendors := pb.GroupByVendor()
	if len(vendors) != 2 || vendors[0].Vendor != "ACME-MOTION" || vendors[1].Vendor != "IN-HOUSE" {
		t.Fatalf("unexpected vendor rollups: %+v", vendors)
	}
	csvBytes, err := pb.ExportCSV()
	if err != nil || !strings.Contains(string(csvBytes), "GJ-CH-101") {
		t.Fatalf("ExportCSV failed: err=%v", err)
	}
	fastCSV, err := pb.ExportFastenersCSV()
	if err != nil || !strings.Contains(string(fastCSV), "CHERRYMAX") {
		t.Fatalf("ExportFastenersCSV failed: err=%v", err)
	}
	if _, err := pb.ExportJSON(); err != nil {
		t.Fatalf("ExportJSON failed: %v", err)
	}
}
