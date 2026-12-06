package main

import "testing"

func TestReportFileName(t *testing.T) {
	tests := []struct {
		camera, lens string
		focal        float64
		want         string
	}{
		{"NIKON Z 7", "NIKKOR Z 50mm f/1.8 S", 50, "NIKON_Z_7_NIKKOR_Z_50mm_f_1.8_S.html"},
		{"NIKON Z 7", "AF-S Micro Nikkor 60mm f/2.8G ED", 60, "NIKON_Z_7_AF-S_Micro_Nikkor_60mm_f_2.8G_ED.html"},
		{"Hasselblad X2D 100C", "XCD 3,5/45P", 45, "Hasselblad_X2D_100C_XCD_3_5_45P_45mm.html"},
		{"Canon EOS R5", "RF85mm F1.2 L USM", 85, "Canon_EOS_R5_RF85mm_F1.2_L_USM.html"},
		{"Sony ILCE-7RM4", "FE 35 mm F1.4 GM", 35, "Sony_ILCE-7RM4_FE_35_mm_F1.4_GM.html"},
		{"FUJIFILM X-T3", "XF18-55mmF2.8-4 R LM OIS", 18, "FUJIFILM_X-T3_XF18-55mmF2.8-4_R_LM_OIS_18mm.html"},
		{"FUJIFILM X-T3", "XF18-55mmF2.8-4 R LM OIS", 55, "FUJIFILM_X-T3_XF18-55mmF2.8-4_R_LM_OIS_55mm.html"},
		{"NIKON Z 7", "NIKKOR Z 24-70mm f/4 S", 35, "NIKON_Z_7_NIKKOR_Z_24-70mm_f_4_S_35mm.html"},
		{"NIKON Z 7", "NIKKOR Z 150mm f/2.8", 50, "NIKON_Z_7_NIKKOR_Z_150mm_f_2.8_50mm.html"},
		{"NIKON Z 7", "", 50, "NIKON_Z_7_50mm.html"},
		{"Ricoh GR III", "18.3mm f/2.8", 18.3, "Ricoh_GR_III_18.3mm_f_2.8.html"},
	}
	for _, tc := range tests {
		g := &reportGroup{camera: tc.camera, lens: tc.lens, focalMM: tc.focal}
		if got := reportFileName(g); got != tc.want {
			t.Errorf("reportFileName(%q, %q, %g) = %q, want %q", tc.camera, tc.lens, tc.focal, got, tc.want)
		}
	}
}
