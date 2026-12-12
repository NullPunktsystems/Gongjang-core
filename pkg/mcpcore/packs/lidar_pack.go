package packs

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore/schema"
	"github.com/NullPunktsystems/Gongjang-core/pkg/optics/lidar"
)

type lidarLCSRequest struct {
	Mesh                *lidar.Mesh `json:"mesh"`
	AzimuthDeg          float64     `json:"azimuth_deg"`
	ElevationDeg        float64     `json:"elevation_deg"`
	BistaticAzDeg       *float64    `json:"bistatic_az_deg,omitempty"`
	BistaticElDeg       *float64    `json:"bistatic_el_deg,omitempty"`
	WavelengthNM        float64     `json:"wavelength_nm"`
	EnableSelfShadowing bool        `json:"enable_self_shadowing,omitempty"`
	TopHotspots         int         `json:"top_hotspots,omitempty"`
}

type lidarStealthRequest struct {
	Mesh                *lidar.Mesh `json:"mesh"`
	SensorPreset        string      `json:"sensor_preset"`
	Weather             string      `json:"weather"`
	FalseAlarmRate      float64     `json:"false_alarm_rate"`
	AzimuthStepDeg      float64     `json:"azimuth_step_deg"`
	ElevationDeg        float64     `json:"elevation_deg"`
	EnableSelfShadowing bool        `json:"enable_self_shadowing,omitempty"`
}

// RegisterLiDAR registers LiDAR optical coating, BRDF/LCS, link-budget, and stealth tools.
func RegisterLiDAR(srv *mcpcore.Server, cfg PackConfig) error {
	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "lidar_coatings_list"),
		Description: "List embedded optical coatings and BRDF reflectance parameters across 905 nm, 1064 nm, and 1550 nm.",
		InputSchema: schema.Object().Build(),
	}, func(_ context.Context, _ json.RawMessage) (any, error) {
		cat, err := lidar.DefaultCatalog()
		if err != nil {
			return nil, schema.InternalErr(fmt.Sprintf("load lidar coating catalog: %v", err))
		}
		list := cat.List()
		return map[string]any{
			"count":    len(list),
			"coatings": list,
		}, nil
	}, mcpcore.Cacheable()); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "lidar_lcs"),
		Description: "Compute monostatic or bistatic Laser Cross Section (LCS, m^2 and dBsm) and per-facet hotspots for a triangle mesh.",
		InputSchema: schema.Object().
			Any("mesh", "lidar.Mesh faceted triangle target", schema.IsRequired()).
			Number("azimuth_deg", "Incident azimuth angle [deg]", schema.Default(0.0)).
			Number("elevation_deg", "Incident elevation angle [deg]", schema.Default(0.0)).
			Number("wavelength_nm", "Laser wavelength [nm] (905, 1064, or 1550)", schema.Default(905.0)).
			Boolean("enable_self_shadowing", "Enable ray-triangle self-shadowing occlusion test", schema.Default(false)).
			Integer("top_hotspots", "Max facet hotspots returned", schema.Default(10), schema.Min(1), schema.Max(100)).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := schema.Decode[lidarLCSRequest](raw)
		if err != nil {
			return nil, err
		}
		if req.Mesh == nil || len(req.Mesh.Facets) == 0 {
			return nil, schema.InvalidParam("mesh with at least one facet is required")
		}
		wi := lidar.DirectionFromAzEl(req.AzimuthDeg, req.ElevationDeg)
		wo := wi
		if req.BistaticAzDeg != nil || req.BistaticElDeg != nil {
			baz := req.AzimuthDeg
			bel := req.ElevationDeg
			if req.BistaticAzDeg != nil {
				baz = *req.BistaticAzDeg
			}
			if req.BistaticElDeg != nil {
				bel = *req.BistaticElDeg
			}
			wo = lidar.DirectionFromAzEl(baz, bel)
		}
		res, err := lidar.ComputeLCS(req.Mesh, wi, wo, lidar.LCSOptions{
			WavelengthNM:        req.WavelengthNM,
			EnableSelfShadowing: req.EnableSelfShadowing,
			TopHotspots:         req.TopHotspots,
		})
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("compute lcs failed: %v", err))
		}
		return res, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "lidar_link_budget"),
		Description: "Evaluate atmospheric transmittance, LiDAR link budget, SNR, detection probability Pd, and Rmax (Pd=0.50/0.90).",
		InputSchema: schema.Object().
			String("sensor_preset", "Sensor preset: 905, 1064, or 1550", schema.Default("1550"), schema.Enum("905", "1064", "1550")).
			String("weather", "Atmospheric condition: clear, haze, maritime, rain, fog", schema.Default("clear"), schema.Enum("clear", "haze", "maritime", "rain", "fog")).
			Number("lcs_m2", "Target laser cross section [m^2]", schema.IsRequired(), schema.Min(0)).
			Number("range_m", "Slant range to target [m]", schema.IsRequired(), schema.Min(1)).
			Number("pfa", "False-alarm probability P_fa", schema.Default(1e-6)).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		presetName, err := args.EnumString("sensor_preset", "1550", "905", "1064", "1550")
		if err != nil {
			return nil, err
		}
		weatherName, err := args.EnumString("weather", "clear", "clear", "haze", "maritime", "rain", "fog")
		if err != nil {
			return nil, err
		}
		lcsM2, err := args.RequireFloat("lcs_m2")
		if err != nil {
			return nil, err
		}
		rangeM, err := args.RequireFloat("range_m")
		if err != nil {
			return nil, err
		}
		pfa, err := args.Float("pfa", 1e-6)
		if err != nil {
			return nil, err
		}
		sensor := resolveLiDARSensorPreset(presetName)
		atmo := lidar.AtmospherePreset(lidar.WeatherCondition(weatherName))
		lb, err := lidar.ComputeLinkBudget(sensor, atmo, lcsM2, rangeM)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("link budget failed: %v", err))
		}
		pd := lidar.DetectionProbability(lb.SinglePulseSNR, pfa, sensor.PulsesIntegrated)
		r50, _ := lidar.MaxDetectionRangeM(sensor, atmo, lcsM2, pfa, 0.50, 50000)
		r90, _ := lidar.MaxDetectionRangeM(sensor, atmo, lcsM2, pfa, 0.90, 50000)
		return map[string]any{
			"sensor":                  sensor.Name,
			"wavelength_nm":           sensor.WavelengthNM,
			"weather":                 atmo.Condition,
			"extinction_per_km":       atmo.ExtinctionPerKM(sensor.WavelengthNM),
			"link_budget":             lb,
			"detection_probability":   pd,
			"max_range_pd50_m":        r50,
			"max_range_pd90_m":        r90,
		}, nil
	}, mcpcore.Cacheable()); err != nil {
		return err
	}

	return srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "lidar_stealth_envelope"),
		Description: "Run a 360-degree polar LiDAR stealth sweep returning polar LCS, Rmax(Pd=0.50/0.90), and peak-aspect facet hotspots.",
		InputSchema: schema.Object().
			Any("mesh", "lidar.Mesh faceted triangle target", schema.IsRequired()).
			String("sensor_preset", "Sensor preset: 905, 1064, or 1550", schema.Default("1550")).
			String("weather", "Weather preset: clear, haze, maritime, rain, fog", schema.Default("clear")).
			Number("false_alarm_rate", "False-alarm probability P_fa", schema.Default(1e-6)).
			Number("azimuth_step_deg", "Azimuth sweep step [deg]", schema.Default(15.0), schema.Min(1), schema.Max(90)).
			Number("elevation_deg", "Elevation angle [deg]", schema.Default(0.0)).
			Boolean("enable_self_shadowing", "Enable self-shadowing", schema.Default(false)).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := schema.Decode[lidarStealthRequest](raw)
		if err != nil {
			return nil, err
		}
		if req.Mesh == nil || len(req.Mesh.Facets) == 0 {
			return nil, schema.InvalidParam("mesh with at least one facet is required")
		}
		summary, err := lidar.EvaluateStealth(req.Mesh, lidar.DetectionConfig{
			Sensor:              resolveLiDARSensorPreset(req.SensorPreset),
			Atmosphere:          lidar.AtmospherePreset(lidar.WeatherCondition(strings.ToLower(strings.TrimSpace(req.Weather)))),
			FalseAlarmRate:      req.FalseAlarmRate,
			AzimuthStepDeg:      req.AzimuthStepDeg,
			ElevationDeg:        req.ElevationDeg,
			EnableSelfShadowing: req.EnableSelfShadowing,
		})
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("evaluate stealth failed: %v", err))
		}
		return summary, nil
	}, mcpcore.Async())
}

func resolveLiDARSensorPreset(name string) lidar.SensorSpec {
	switch strings.TrimSpace(name) {
	case "905":
		return lidar.PresetAutomotive905()
	case "1064":
		return lidar.PresetTactical1064()
	default:
		return lidar.PresetEyeSafe1550()
	}
}
