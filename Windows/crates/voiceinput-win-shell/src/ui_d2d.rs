#![cfg(windows)]

use std::fs;
use std::path::Path;
use windows::core::{w, HSTRING, PCWSTR};
use windows::Win32::Foundation::GENERIC_WRITE;
use windows::Win32::Graphics::Direct2D::Common::{
    D2D1_ALPHA_MODE_PREMULTIPLIED, D2D1_COLOR_F, D2D1_PIXEL_FORMAT, D2D_POINT_2F, D2D_RECT_F,
};
use windows::Win32::Graphics::Direct2D::{
    D2D1CreateFactory, ID2D1Factory, ID2D1RenderTarget, ID2D1SolidColorBrush,
    D2D1_DRAW_TEXT_OPTIONS_NONE, D2D1_ELLIPSE, D2D1_FACTORY_TYPE_SINGLE_THREADED,
    D2D1_RENDER_TARGET_PROPERTIES, D2D1_RENDER_TARGET_TYPE_DEFAULT, D2D1_ROUNDED_RECT,
};
use windows::Win32::Graphics::DirectWrite::{
    DWriteCreateFactory, IDWriteFactory, IDWriteTextFormat, DWRITE_FACTORY_TYPE_SHARED,
    DWRITE_FONT_STRETCH_NORMAL, DWRITE_FONT_STYLE_NORMAL, DWRITE_FONT_WEIGHT,
    DWRITE_FONT_WEIGHT_BOLD, DWRITE_FONT_WEIGHT_MEDIUM, DWRITE_FONT_WEIGHT_REGULAR,
    DWRITE_FONT_WEIGHT_SEMI_BOLD, DWRITE_PARAGRAPH_ALIGNMENT_CENTER,
    DWRITE_PARAGRAPH_ALIGNMENT_NEAR, DWRITE_TEXT_ALIGNMENT, DWRITE_TEXT_ALIGNMENT_CENTER,
    DWRITE_TEXT_ALIGNMENT_LEADING, DWRITE_TEXT_ALIGNMENT_TRAILING,
};
use windows::Win32::Graphics::Dxgi::Common::DXGI_FORMAT_B8G8R8A8_UNORM;
use windows::Win32::Graphics::Imaging::{
    CLSID_WICImagingFactory, GUID_ContainerFormatPng, GUID_WICPixelFormat32bppPBGRA,
    IWICBitmapFrameEncode, IWICImagingFactory, WICBitmapCacheOnLoad, WICBitmapEncoderNoCache,
};
use windows::Win32::System::Com::{
    CoCreateInstance, CoInitializeEx, CoUninitialize, CLSCTX_INPROC_SERVER, COINIT_APARTMENTTHREADED,
};

#[derive(Clone, Copy)]
pub struct Palette {
    pub canvas: D2D1_COLOR_F,
    pub surface: D2D1_COLOR_F,
    pub surface_elevated: D2D1_COLOR_F,
    pub border: D2D1_COLOR_F,
    pub text_primary: D2D1_COLOR_F,
    pub text_secondary: D2D1_COLOR_F,
    pub accent_blue: D2D1_COLOR_F,
    pub accent_green: D2D1_COLOR_F,
    pub accent_amber: D2D1_COLOR_F,
    pub accent_purple: D2D1_COLOR_F,
    pub accent_red: D2D1_COLOR_F,
    pub pill_bg: D2D1_COLOR_F,
}

fn rgba(r: u8, g: u8, b: u8, a: f32) -> D2D1_COLOR_F {
    D2D1_COLOR_F {
        r: r as f32 / 255.0,
        g: g as f32 / 255.0,
        b: b as f32 / 255.0,
        a,
    }
}

pub fn dark_palette() -> Palette {
    Palette {
        canvas: rgba(15, 17, 23, 1.0),
        surface: rgba(24, 27, 36, 1.0),
        surface_elevated: rgba(34, 39, 52, 1.0),
        border: rgba(62, 70, 92, 0.72),
        text_primary: rgba(244, 246, 250, 1.0),
        text_secondary: rgba(156, 166, 188, 1.0),
        accent_blue: rgba(59, 130, 246, 1.0),
        accent_green: rgba(34, 197, 94, 1.0),
        accent_amber: rgba(245, 158, 11, 1.0),
        accent_purple: rgba(168, 85, 247, 1.0),
        accent_red: rgba(239, 68, 68, 1.0),
        pill_bg: rgba(18, 21, 29, 0.96),
    }
}

pub fn light_palette() -> Palette {
    Palette {
        canvas: rgba(244, 246, 251, 1.0),
        surface: rgba(255, 255, 255, 1.0),
        surface_elevated: rgba(247, 249, 253, 1.0),
        border: rgba(214, 221, 234, 1.0),
        text_primary: rgba(19, 24, 36, 1.0),
        text_secondary: rgba(98, 108, 128, 1.0),
        accent_blue: rgba(37, 99, 235, 1.0),
        accent_green: rgba(22, 163, 74, 1.0),
        accent_amber: rgba(217, 119, 6, 1.0),
        accent_purple: rgba(147, 51, 234, 1.0),
        accent_red: rgba(220, 38, 38, 1.0),
        pill_bg: rgba(255, 255, 255, 0.98),
    }
}

#[derive(Clone, Copy, Debug)]
pub enum CapsuleVisualState {
    Listening,
    McpForcedListening,
    Polishing,
    InsertedWithUndo,
    FallbackCopiedAmber,
    InterruptedRecovery,
}

pub struct D2DRenderer {
    d2d: ID2D1Factory,
    dwrite: IDWriteFactory,
    wic: IWICImagingFactory,
}

impl D2DRenderer {
    pub fn new() -> windows::core::Result<Self> {
        unsafe {
            let d2d: ID2D1Factory = D2D1CreateFactory(D2D1_FACTORY_TYPE_SINGLE_THREADED, None)?;
            let dwrite: IDWriteFactory = DWriteCreateFactory(DWRITE_FACTORY_TYPE_SHARED)?;
            let wic: IWICImagingFactory =
                CoCreateInstance(&CLSID_WICImagingFactory, None, CLSCTX_INPROC_SERVER)?;
            Ok(Self { d2d, dwrite, wic })
        }
    }

    pub fn d2d_factory(&self) -> &ID2D1Factory {
        &self.d2d
    }

    unsafe fn brush(&self, rt: &ID2D1RenderTarget, color: D2D1_COLOR_F) -> windows::core::Result<ID2D1SolidColorBrush> {
        rt.CreateSolidColorBrush(&color, None)
    }

    unsafe fn text_format(
        &self,
        size: f32,
        weight: DWRITE_FONT_WEIGHT,
        align: DWRITE_TEXT_ALIGNMENT,
        v_center: bool,
    ) -> windows::core::Result<IDWriteTextFormat> {
        let fmt = self.dwrite.CreateTextFormat(
            w!("Microsoft YaHei UI"),
            None,
            weight,
            DWRITE_FONT_STYLE_NORMAL,
            DWRITE_FONT_STRETCH_NORMAL,
            size,
            w!("zh-CN"),
        )?;
        fmt.SetTextAlignment(align)?;
        fmt.SetParagraphAlignment(if v_center {
            DWRITE_PARAGRAPH_ALIGNMENT_CENTER
        } else {
            DWRITE_PARAGRAPH_ALIGNMENT_NEAR
        })?;
        Ok(fmt)
    }

    unsafe fn draw_text(
        &self,
        rt: &ID2D1RenderTarget,
        text: &str,
        rect: D2D_RECT_F,
        size: f32,
        weight: DWRITE_FONT_WEIGHT,
        color: D2D1_COLOR_F,
        align: DWRITE_TEXT_ALIGNMENT,
        v_center: bool,
    ) -> windows::core::Result<()> {
        let wide: Vec<u16> = text.encode_utf16().collect();
        let fmt = self.text_format(size, weight, align, v_center)?;
        let br = self.brush(rt, color)?;
        rt.DrawText(&wide, &fmt, &rect, &br, D2D1_DRAW_TEXT_OPTIONS_NONE, Default::default());
        Ok(())
    }

    unsafe fn fill_round_rect(
        &self,
        rt: &ID2D1RenderTarget,
        x: f32,
        y: f32,
        w: f32,
        h: f32,
        r: f32,
        fill: D2D1_COLOR_F,
        stroke: Option<(D2D1_COLOR_F, f32)>,
    ) -> windows::core::Result<()> {
        let rr = D2D1_ROUNDED_RECT {
            rect: D2D_RECT_F {
                left: x,
                top: y,
                right: x + w,
                bottom: y + h,
            },
            radiusX: r,
            radiusY: r,
        };
        let br = self.brush(rt, fill)?;
        rt.FillRoundedRectangle(&rr, &br);
        if let Some((sc, sw)) = stroke {
            let sbr = self.brush(rt, sc)?;
            rt.DrawRoundedRectangle(&rr, &sbr, sw, None);
        }
        Ok(())
    }

    /// Shared Direct2D capsule drawing routine used by BOTH the live Win32 topmost capsule window
    /// and headless `--render-screenshots` PNG capture.
    pub unsafe fn draw_floating_capsule(
        &self,
        rt: &ID2D1RenderTarget,
        x: f32,
        y: f32,
        w: f32,
        h: f32,
        state: CapsuleVisualState,
        pal: &Palette,
    ) -> windows::core::Result<()> {
        let border_color = match state {
            CapsuleVisualState::McpForcedListening => pal.accent_purple,
            CapsuleVisualState::FallbackCopiedAmber => pal.accent_amber,
            CapsuleVisualState::InsertedWithUndo => pal.accent_green,
            CapsuleVisualState::InterruptedRecovery => pal.accent_red,
            _ => pal.border,
        };

        self.fill_round_rect(rt, x, y, w, h, h * 0.5, pal.pill_bg, Some((border_color, 1.5)))?;

        match state {
            CapsuleVisualState::Listening => {
                // Pulsing mic dot
                let dot_br = self.brush(rt, pal.accent_red)?;
                rt.FillEllipse(
                    &D2D1_ELLIPSE {
                        point: D2D_POINT_2F { x: x + 22.0, y: y + h * 0.5 },
                        radiusX: 5.5,
                        radiusY: 5.5,
                    },
                    &dot_br,
                );
                // 7 animated waveform bars
                let heights = [8.0f32, 16.0, 22.0, 14.0, 24.0, 18.0, 10.0];
                let bar_br = self.brush(rt, pal.accent_blue)?;
                for (i, bh) in heights.iter().enumerate() {
                    let bx = x + 38.0 + i as f32 * 6.5;
                    let by = y + (h - bh) * 0.5;
                    let rr = D2D1_ROUNDED_RECT {
                        rect: D2D_RECT_F { left: bx, top: by, right: bx + 3.6, bottom: by + bh },
                        radiusX: 1.8,
                        radiusY: 1.8,
                    };
                    rt.FillRoundedRectangle(&rr, &bar_br);
                }
                self.draw_text(
                    rt,
                    "正在聆听 · 00:04",
                    D2D_RECT_F { left: x + 94.0, top: y, right: x + w - 82.0, bottom: y + h },
                    13.0,
                    DWRITE_FONT_WEIGHT_MEDIUM,
                    pal.text_primary,
                    DWRITE_TEXT_ALIGNMENT_LEADING,
                    true,
                )?;
                self.fill_round_rect(rt, x + w - 74.0, y + 10.0, 58.0, h - 20.0, 10.0, pal.surface_elevated, Some((pal.border, 1.0)))?;
                self.draw_text(
                    rt,
                    "书面",
                    D2D_RECT_F { left: x + w - 74.0, top: y + 10.0, right: x + w - 16.0, bottom: y + h - 10.0 },
                    11.5,
                    DWRITE_FONT_WEIGHT_SEMI_BOLD,
                    pal.accent_blue,
                    DWRITE_TEXT_ALIGNMENT_CENTER,
                    true,
                )?;
            }
            CapsuleVisualState::McpForcedListening => {
                // Vivid mandatory MCP anti-silent-recording badge
                self.fill_round_rect(rt, x + 12.0, y + 10.0, 50.0, h - 20.0, 10.0, pal.accent_purple, None)?;
                self.draw_text(
                    rt,
                    "MCP",
                    D2D_RECT_F { left: x + 12.0, top: y + 10.0, right: x + 62.0, bottom: y + h - 10.0 },
                    11.5,
                    DWRITE_FONT_WEIGHT_BOLD,
                    rgba(255, 255, 255, 1.0),
                    DWRITE_TEXT_ALIGNMENT_CENTER,
                    true,
                )?;
                let heights = [10.0f32, 20.0, 15.0, 24.0, 12.0];
                let bar_br = self.brush(rt, pal.accent_purple)?;
                for (i, bh) in heights.iter().enumerate() {
                    let bx = x + 72.0 + i as f32 * 6.5;
                    let by = y + (h - bh) * 0.5;
                    rt.FillRoundedRectangle(
                        &D2D1_ROUNDED_RECT {
                            rect: D2D_RECT_F { left: bx, top: by, right: bx + 3.6, bottom: by + bh },
                            radiusX: 1.8,
                            radiusY: 1.8,
                        },
                        &bar_br,
                    );
                }
                self.draw_text(
                    rt,
                    "本地 Agent 语音采集（不可隐藏）",
                    D2D_RECT_F { left: x + 112.0, top: y, right: x + w - 16.0, bottom: y + h },
                    12.5,
                    DWRITE_FONT_WEIGHT_MEDIUM,
                    pal.text_primary,
                    DWRITE_TEXT_ALIGNMENT_LEADING,
                    true,
                )?;
            }
            CapsuleVisualState::Polishing => {
                let dot_br = self.brush(rt, pal.accent_blue)?;
                rt.DrawEllipse(
                    &D2D1_ELLIPSE {
                        point: D2D_POINT_2F { x: x + 24.0, y: y + h * 0.5 },
                        radiusX: 8.0,
                        radiusY: 8.0,
                    },
                    &dot_br,
                    2.2,
                    None,
                );
                self.draw_text(
                    rt,
                    "本地 ONNX 识别与书面整理中...",
                    D2D_RECT_F { left: x + 44.0, top: y, right: x + w - 16.0, bottom: y + h },
                    13.0,
                    DWRITE_FONT_WEIGHT_MEDIUM,
                    pal.text_primary,
                    DWRITE_TEXT_ALIGNMENT_LEADING,
                    true,
                )?;
            }
            CapsuleVisualState::InsertedWithUndo => {
                let dot_br = self.brush(rt, pal.accent_green)?;
                rt.FillEllipse(
                    &D2D1_ELLIPSE {
                        point: D2D_POINT_2F { x: x + 22.0, y: y + h * 0.5 },
                        radiusX: 6.0,
                        radiusY: 6.0,
                    },
                    &dot_br,
                );
                self.draw_text(
                    rt,
                    "已写入光标处（剪贴板已无损保护）",
                    D2D_RECT_F { left: x + 38.0, top: y, right: x + w - 92.0, bottom: y + h },
                    12.5,
                    DWRITE_FONT_WEIGHT_MEDIUM,
                    pal.text_primary,
                    DWRITE_TEXT_ALIGNMENT_LEADING,
                    true,
                )?;
                self.fill_round_rect(rt, x + w - 84.0, y + 9.0, 70.0, h - 18.0, 11.0, pal.surface_elevated, Some((pal.accent_green, 1.0)))?;
                self.draw_text(
                    rt,
                    "撤销 3s",
                    D2D_RECT_F { left: x + w - 84.0, top: y + 9.0, right: x + w - 14.0, bottom: y + h - 9.0 },
                    11.5,
                    DWRITE_FONT_WEIGHT_SEMI_BOLD,
                    pal.accent_green,
                    DWRITE_TEXT_ALIGNMENT_CENTER,
                    true,
                )?;
            }
            CapsuleVisualState::FallbackCopiedAmber => {
                let dot_br = self.brush(rt, pal.accent_amber)?;
                rt.FillEllipse(
                    &D2D1_ELLIPSE {
                        point: D2D_POINT_2F { x: x + 22.0, y: y + h * 0.5 },
                        radiusX: 6.0,
                        radiusY: 6.0,
                    },
                    &dot_br,
                );
                self.draw_text(
                    rt,
                    "管理员/切窗安全降级 · 已复制，按 Ctrl+V 粘贴",
                    D2D_RECT_F { left: x + 38.0, top: y, right: x + w - 14.0, bottom: y + h },
                    12.0,
                    DWRITE_FONT_WEIGHT_MEDIUM,
                    pal.accent_amber,
                    DWRITE_TEXT_ALIGNMENT_LEADING,
                    true,
                )?;
            }
            CapsuleVisualState::InterruptedRecovery => {
                let dot_br = self.brush(rt, pal.accent_red)?;
                rt.FillEllipse(
                    &D2D1_ELLIPSE {
                        point: D2D_POINT_2F { x: x + 22.0, y: y + h * 0.5 },
                        radiusX: 6.0,
                        radiusY: 6.0,
                    },
                    &dot_br,
                );
                self.draw_text(
                    rt,
                    "音频路由中断 · 录音已安全暂存，未自动粘贴",
                    D2D_RECT_F { left: x + 38.0, top: y, right: x + w - 86.0, bottom: y + h },
                    12.0,
                    DWRITE_FONT_WEIGHT_MEDIUM,
                    pal.text_primary,
                    DWRITE_TEXT_ALIGNMENT_LEADING,
                    true,
                )?;
                self.fill_round_rect(rt, x + w - 78.0, y + 9.0, 64.0, h - 18.0, 11.0, pal.accent_blue, None)?;
                self.draw_text(
                    rt,
                    "去恢复",
                    D2D_RECT_F { left: x + w - 78.0, top: y + 9.0, right: x + w - 14.0, bottom: y + h - 9.0 },
                    11.5,
                    DWRITE_FONT_WEIGHT_SEMI_BOLD,
                    rgba(255, 255, 255, 1.0),
                    DWRITE_TEXT_ALIGNMENT_CENTER,
                    true,
                )?;
            }
        }
        Ok(())
    }

    /// Renders a logical DIP canvas at crisp 2x HiDPI (192 DPI) into a PNG file via Direct2D + WIC.
    unsafe fn render_png<F>(&self, path: &Path, logical_w: u32, logical_h: u32, draw: F) -> windows::core::Result<()>
    where
        F: FnOnce(&ID2D1RenderTarget, f32, f32) -> windows::core::Result<()>,
    {
        let px_w = logical_w * 2;
        let px_h = logical_h * 2;
        let bitmap = self.wic.CreateBitmap(
            px_w,
            px_h,
            &GUID_WICPixelFormat32bppPBGRA,
            WICBitmapCacheOnLoad,
        )?;
        let props = D2D1_RENDER_TARGET_PROPERTIES {
            r#type: D2D1_RENDER_TARGET_TYPE_DEFAULT,
            pixelFormat: D2D1_PIXEL_FORMAT {
                format: DXGI_FORMAT_B8G8R8A8_UNORM,
                alphaMode: D2D1_ALPHA_MODE_PREMULTIPLIED,
            },
            dpiX: 192.0,
            dpiY: 192.0,
            ..Default::default()
        };
        let rt = self.d2d.CreateWicBitmapRenderTarget(&bitmap, &props)?;
        rt.BeginDraw();
        draw(&rt, logical_w as f32, logical_h as f32)?;
        rt.EndDraw(None, None)?;

        let stream = self.wic.CreateStream()?;
        let wide_path = HSTRING::from(path.to_string_lossy().as_ref());
        stream.InitializeFromFilename(PCWSTR(wide_path.as_ptr()), GENERIC_WRITE.0)?;
        let encoder = self.wic.CreateEncoder(&GUID_ContainerFormatPng, std::ptr::null())?;
        encoder.Initialize(&stream, WICBitmapEncoderNoCache)?;
        let mut frame: Option<IWICBitmapFrameEncode> = None;
        encoder.CreateNewFrame(&mut frame, std::ptr::null_mut())?;
        let frame = frame.unwrap();
        frame.Initialize(None)?;
        frame.SetSize(px_w, px_h)?;
        let mut fmt = GUID_WICPixelFormat32bppPBGRA;
        frame.SetPixelFormat(&mut fmt)?;
        frame.WriteSource(&bitmap, std::ptr::null())?;
        frame.Commit()?;
        encoder.Commit()?;
        Ok(())
    }

    pub unsafe fn export_all_mvp_screenshots(&self, out_dir: &Path) -> windows::core::Result<Vec<String>> {
        fs::create_dir_all(out_dir).ok();
        let mut generated = Vec::new();

        // 1. 6-State Floating Capsule Showcase (Dark + Light side-by-side)
        let p1 = out_dir.join("01-floating-capsules-showcase.png");
        self.render_png(&p1, 920, 520, |rt, w, h| {
            let dark = dark_palette();
            let light = light_palette();
            rt.Clear(Some(&dark.canvas));
            // Right half light canvas
            let light_br = self.brush(rt, light.canvas)?;
            rt.FillRectangle(&D2D_RECT_F { left: w * 0.5, top: 0.0, right: w, bottom: h }, &light_br);

            self.draw_text(rt, "VoiceInput Windows · 悬浮听写胶囊 6 态（深色）", D2D_RECT_F { left: 28.0, top: 20.0, right: w * 0.5 - 20.0, bottom: 50.0 }, 15.0, DWRITE_FONT_WEIGHT_BOLD, dark.text_primary, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;
            self.draw_text(rt, "VoiceInput Windows · 悬浮听写胶囊 6 态（浅色）", D2D_RECT_F { left: w * 0.5 + 28.0, top: 20.0, right: w - 20.0, bottom: 50.0 }, 15.0, DWRITE_FONT_WEIGHT_BOLD, light.text_primary, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;

            let states = [
                CapsuleVisualState::Listening,
                CapsuleVisualState::McpForcedListening,
                CapsuleVisualState::Polishing,
                CapsuleVisualState::InsertedWithUndo,
                CapsuleVisualState::FallbackCopiedAmber,
                CapsuleVisualState::InterruptedRecovery,
            ];
            for (idx, st) in states.iter().enumerate() {
                let cy = 72.0 + idx as f32 * 70.0;
                self.draw_floating_capsule(rt, 28.0, cy, 404.0, 48.0, *st, &dark)?;
                self.draw_floating_capsule(rt, w * 0.5 + 28.0, cy, 404.0, 48.0, *st, &light)?;
            }
            Ok(())
        })?;
        generated.push(p1.to_string_lossy().to_string());

        // 2 & 3. Lightweight Tray Popover (Dark & Light)
        for (fname, pal) in [
            ("02-tray-popover-dark.png", dark_palette()),
            ("03-tray-popover-light.png", light_palette()),
        ] {
            let p = out_dir.join(fname);
            self.render_png(&p, 420, 560, |rt, w, h| {
                rt.Clear(Some(&pal.canvas));
                self.fill_round_rect(rt, 12.0, 12.0, w - 24.0, h - 24.0, 16.0, pal.surface, Some((pal.border, 1.2)))?;

                // Header
                self.draw_text(rt, "VoiceInput", D2D_RECT_F { left: 28.0, top: 26.0, right: 200.0, bottom: 54.0 }, 18.0, DWRITE_FONT_WEIGHT_BOLD, pal.text_primary, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;
                self.fill_round_rect(rt, w - 134.0, 29.0, 106.0, 24.0, 12.0, pal.surface_elevated, Some((pal.accent_green, 1.0)))?;
                self.draw_text(rt, "100% 本地离线", D2D_RECT_F { left: w - 134.0, top: 29.0, right: w - 28.0, bottom: 53.0 }, 11.0, DWRITE_FONT_WEIGHT_SEMI_BOLD, pal.accent_green, DWRITE_TEXT_ALIGNMENT_CENTER, true)?;

                // Hotkey & Mic status card
                self.fill_round_rect(rt, 28.0, 66.0, w - 56.0, 58.0, 12.0, pal.surface_elevated, Some((pal.border, 1.0)))?;
                self.draw_text(rt, "全局热键：Ctrl+Alt+Space（按住说话）", D2D_RECT_F { left: 40.0, top: 72.0, right: w - 40.0, bottom: 94.0 }, 12.5, DWRITE_FONT_WEIGHT_SEMI_BOLD, pal.text_primary, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;
                self.draw_text(rt, "物理麦已锁定：Realtek 阵列（蓝牙 A2DP 受保护）", D2D_RECT_F { left: 40.0, top: 96.0, right: w - 40.0, bottom: 118.0 }, 11.0, DWRITE_FONT_WEIGHT_REGULAR, pal.text_secondary, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;

                // 3-Mode Segmented Picker
                self.fill_round_rect(rt, 28.0, 136.0, w - 56.0, 34.0, 10.0, pal.surface_elevated, Some((pal.border, 1.0)))?;
                let seg_w = (w - 64.0) / 3.0;
                self.fill_round_rect(rt, 32.0 + seg_w * 2.0, 140.0, seg_w, 26.0, 8.0, pal.accent_blue, None)?;
                for (i, label) in ["原样转写", "轻度去口癖", "书面整理"].iter().enumerate() {
                    let sx = 32.0 + seg_w * i as f32;
                    let col = if i == 2 { rgba(255, 255, 255, 1.0) } else { pal.text_secondary };
                    self.draw_text(rt, label, D2D_RECT_F { left: sx, top: 140.0, right: sx + seg_w, bottom: 166.0 }, 12.0, DWRITE_FONT_WEIGHT_SEMI_BOLD, col, DWRITE_TEXT_ALIGNMENT_CENTER, true)?;
                }

                // Pending recovery banner
                self.fill_round_rect(rt, 28.0, 182.0, w - 56.0, 44.0, 10.0, rgba(245, 158, 11, 0.14), Some((pal.accent_amber, 1.0)))?;
                self.draw_text(rt, "1 条中断录音待恢复（2.4s · 未误贴）", D2D_RECT_F { left: 40.0, top: 182.0, right: w - 108.0, bottom: 226.0 }, 12.0, DWRITE_FONT_WEIGHT_MEDIUM, pal.accent_amber, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;
                self.fill_round_rect(rt, w - 104.0, 191.0, 66.0, 26.0, 8.0, pal.accent_amber, None)?;
                self.draw_text(rt, "继续转写", D2D_RECT_F { left: w - 104.0, top: 191.0, right: w - 38.0, bottom: 217.0 }, 11.0, DWRITE_FONT_WEIGHT_BOLD, rgba(255, 255, 255, 1.0), DWRITE_TEXT_ALIGNMENT_CENTER, true)?;

                // Recent history list
                self.draw_text(rt, "最近本地听写记录（SQLite WAL）", D2D_RECT_F { left: 28.0, top: 238.0, right: w - 28.0, bottom: 260.0 }, 11.5, DWRITE_FONT_WEIGHT_SEMI_BOLD, pal.text_secondary, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;
                let records = [
                    ("code.exe · 书面", "请把 VoiceInput Windows 版本的 DirectML 检测逻辑接入模型设置页。"),
                    ("wechat.exe · 轻度", "下午四点开会同步一下 Windows 10 兼容性测试结果。"),
                    ("chrome.exe · 原样", "GitHub Actions windows-latest 自动化门禁已经全部跑绿。"),
                ];
                for (i, (meta, body)) in records.iter().enumerate() {
                    let ry = 266.0 + i as f32 * 74.0;
                    self.fill_round_rect(rt, 28.0, ry, w - 56.0, 64.0, 10.0, pal.surface_elevated, Some((pal.border, 1.0)))?;
                    self.draw_text(rt, meta, D2D_RECT_F { left: 40.0, top: ry + 6.0, right: w - 40.0, bottom: ry + 24.0 }, 10.5, DWRITE_FONT_WEIGHT_SEMI_BOLD, pal.accent_blue, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;
                    self.draw_text(rt, body, D2D_RECT_F { left: 40.0, top: ry + 24.0, right: w - 40.0, bottom: ry + 58.0 }, 12.0, DWRITE_FONT_WEIGHT_REGULAR, pal.text_primary, DWRITE_TEXT_ALIGNMENT_LEADING, false)?;
                }

                // Footer bar: memory + MCP status
                self.draw_text(rt, "常驻内存：24.8 MB  ·  MCP：已关闭  ·  Win32 Direct2D", D2D_RECT_F { left: 28.0, top: h - 52.0, right: w - 28.0, bottom: h - 22.0 }, 11.0, DWRITE_FONT_WEIGHT_REGULAR, pal.text_secondary, DWRITE_TEXT_ALIGNMENT_CENTER, true)?;
                Ok(())
            })?;
            generated.push(p.to_string_lossy().to_string());
        }

        // 4. 3-Step First-Run Onboarding
        let p4 = out_dir.join("04-onboarding-3step.png");
        self.render_png(&p4, 780, 520, |rt, w, h| {
            let pal = dark_palette();
            rt.Clear(Some(&pal.canvas));
            self.fill_round_rect(rt, 20.0, 20.0, w - 40.0, h - 40.0, 18.0, pal.surface, Some((pal.border, 1.2)))?;

            self.draw_text(rt, "欢迎使用 VoiceInput for Windows", D2D_RECT_F { left: 44.0, top: 38.0, right: w - 44.0, bottom: 72.0 }, 22.0, DWRITE_FONT_WEIGHT_BOLD, pal.text_primary, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;
            self.draw_text(rt, "100% 本地离线 · 零云端上传 · 零 WebView2 / Electron 依赖 · 兼容 Windows 10 & 11", D2D_RECT_F { left: 44.0, top: 74.0, right: w - 44.0, bottom: 98.0 }, 12.5, DWRITE_FONT_WEIGHT_REGULAR, pal.text_secondary, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;

            // Step indicator pills
            let steps = ["1. 隐私承诺", "2. 麦克风与热键自检", "3. 按需选择 ONNX 模型档位"];
            for (i, s) in steps.iter().enumerate() {
                let sx = 44.0 + i as f32 * 232.0;
                let active = i == 2;
                self.fill_round_rect(rt, sx, 114.0, 218.0, 34.0, 10.0, if active { pal.accent_blue } else { pal.surface_elevated }, Some((pal.border, 1.0)))?;
                self.draw_text(rt, s, D2D_RECT_F { left: sx, top: 114.0, right: sx + 218.0, bottom: 148.0 }, 12.0, DWRITE_FONT_WEIGHT_SEMI_BOLD, if active { rgba(255, 255, 255, 1.0) } else { pal.text_secondary }, DWRITE_TEXT_ALIGNMENT_CENTER, true)?;
            }

            // 3 On-demand model tier cards (zero bundled weights!)
            let cards = [
                ("零下载极速启动档", "0 MB · 规则润色", "开箱即用，常驻内存 ≤ 35 MB，无网络也可立即体验完整托盘与词库能力。", false),
                ("ONNX 轻量中英混说档（推荐）", "260 MB · DirectML / CPU", "SenseVoice-Small INT8 + 规则润色，适配 8 GB 内存，按需下载并 SHA-256 校验。", true),
                ("ONNX 高精度 + 本地润色档", "1.24 GB · DirectML GPU/NPU", "Paraformer-zh INT8 + Qwen2.5-1.5B INT4，适配 16 GB+ 内存，空闲 5 分钟自动卸载。", false),
            ];
            for (i, (title, badge, desc, rec)) in cards.iter().enumerate() {
                let cy = 166.0 + i as f32 * 88.0;
                let stroke = if *rec { (pal.accent_blue, 1.8) } else { (pal.border, 1.0) };
                self.fill_round_rect(rt, 44.0, cy, w - 88.0, 76.0, 12.0, pal.surface_elevated, Some(stroke))?;
                self.draw_text(rt, title, D2D_RECT_F { left: 60.0, top: cy + 10.0, right: 440.0, bottom: cy + 34.0 }, 14.0, DWRITE_FONT_WEIGHT_BOLD, pal.text_primary, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;
                self.draw_text(rt, badge, D2D_RECT_F { left: 450.0, top: cy + 10.0, right: w - 60.0, bottom: cy + 34.0 }, 12.0, DWRITE_FONT_WEIGHT_SEMI_BOLD, if *rec { pal.accent_blue } else { pal.accent_green }, DWRITE_TEXT_ALIGNMENT_TRAILING, true)?;
                self.draw_text(rt, desc, D2D_RECT_F { left: 60.0, top: cy + 38.0, right: w - 60.0, bottom: cy + 68.0 }, 11.5, DWRITE_FONT_WEIGHT_REGULAR, pal.text_secondary, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;
            }

            // Bottom action buttons
            self.fill_round_rect(rt, 44.0, h - 74.0, 180.0, 36.0, 10.0, pal.surface_elevated, Some((pal.border, 1.0)))?;
            self.draw_text(rt, "导入本地离线模型目录", D2D_RECT_F { left: 44.0, top: h - 74.0, right: 224.0, bottom: h - 38.0 }, 12.0, DWRITE_FONT_WEIGHT_MEDIUM, pal.text_primary, DWRITE_TEXT_ALIGNMENT_CENTER, true)?;
            self.fill_round_rect(rt, w - 224.0, h - 74.0, 180.0, 36.0, 10.0, pal.accent_blue, None)?;
            self.draw_text(rt, "按需下载并开始使用", D2D_RECT_F { left: w - 224.0, top: h - 74.0, right: w - 44.0, bottom: h - 38.0 }, 12.5, DWRITE_FONT_WEIGHT_BOLD, rgba(255, 255, 255, 1.0), DWRITE_TEXT_ALIGNMENT_CENTER, true)?;
            Ok(())
        })?;
        generated.push(p4.to_string_lossy().to_string());

        // 5. 5-Section Settings Center (Local MCP & Redacted Diagnostics view)
        let p5 = out_dir.join("05-settings-center-mcp.png");
        self.render_png(&p5, 860, 560, |rt, w, h| {
            let pal = dark_palette();
            rt.Clear(Some(&pal.canvas));
            self.fill_round_rect(rt, 16.0, 16.0, w - 32.0, h - 32.0, 16.0, pal.surface, Some((pal.border, 1.2)))?;

            // Left sidebar (5 sections)
            self.fill_round_rect(rt, 16.0, 16.0, 200.0, h - 32.0, 16.0, pal.surface_elevated, Some((pal.border, 1.0)))?;
            self.draw_text(rt, "设置中心", D2D_RECT_F { left: 34.0, top: 32.0, right: 200.0, bottom: 62.0 }, 16.0, DWRITE_FONT_WEIGHT_BOLD, pal.text_primary, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;
            let nav = ["通用与热键", "音频与降噪", "模型与内存", "词库与历史", "本地 MCP 与诊断"];
            for (i, item) in nav.iter().enumerate() {
                let ny = 78.0 + i as f32 * 44.0;
                let selected = i == 4;
                if selected {
                    self.fill_round_rect(rt, 28.0, ny, 176.0, 36.0, 9.0, pal.accent_blue, None)?;
                }
                self.draw_text(rt, item, D2D_RECT_F { left: 42.0, top: ny, right: 196.0, bottom: ny + 36.0 }, 13.0, if selected { DWRITE_FONT_WEIGHT_SEMI_BOLD } else { DWRITE_FONT_WEIGHT_REGULAR }, if selected { rgba(255, 255, 255, 1.0) } else { pal.text_secondary }, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;
            }

            // Right content pane: Local Agent MCP + Diagnostics
            let rx = 240.0;
            let rw = w - rx - 36.0;
            self.draw_text(rt, "本地 Agent MCP Server 与隐私诊断", D2D_RECT_F { left: rx, top: 32.0, right: rx + rw, bottom: 62.0 }, 18.0, DWRITE_FONT_WEIGHT_BOLD, pal.text_primary, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;

            // MCP Security Card
            self.fill_round_rect(rt, rx, 76.0, rw, 152.0, 12.0, pal.surface_elevated, Some((pal.accent_purple, 1.2)))?;
            self.draw_text(rt, "本地 Named Pipe MCP 服务（默认关闭 · 零 TCP 端口）", D2D_RECT_F { left: rx + 18.0, top: 88.0, right: rx + rw - 90.0, bottom: 114.0 }, 14.0, DWRITE_FONT_WEIGHT_BOLD, pal.text_primary, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;
            self.fill_round_rect(rt, rx + rw - 82.0, 90.0, 64.0, 24.0, 12.0, pal.accent_purple, None)?;
            self.draw_text(rt, "已授权", D2D_RECT_F { left: rx + rw - 82.0, top: 90.0, right: rx + rw - 18.0, bottom: 114.0 }, 11.0, DWRITE_FONT_WEIGHT_BOLD, rgba(255, 255, 255, 1.0), DWRITE_TEXT_ALIGNMENT_CENTER, true)?;
            self.draw_text(rt, "端点：\\\\.\\pipe\\voiceinput-mcp   |   ACL：D:P(A;;GA;;;<CURRENT_USER_SID>)", D2D_RECT_F { left: rx + 18.0, top: 120.0, right: rx + rw - 18.0, bottom: 142.0 }, 11.5, DWRITE_FONT_WEIGHT_MEDIUM, pal.accent_blue, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;
            self.draw_text(rt, "暴露 7 Tools + 4 Resources（协议 2025-03-26）。每次 capture_dictation 强制弹出不可隐藏的紫色 MCP 胶囊与托盘波形动画，严格杜绝任何静默暗录。", D2D_RECT_F { left: rx + 18.0, top: 146.0, right: rx + rw - 18.0, bottom: 186.0 }, 11.5, DWRITE_FONT_WEIGHT_REGULAR, pal.text_secondary, DWRITE_TEXT_ALIGNMENT_LEADING, false)?;
            self.fill_round_rect(rt, rx + 18.0, 192.0, 236.0, 26.0, 8.0, pal.accent_blue, None)?;
            self.draw_text(rt, "复制 Claude Desktop / Cursor 配置 JSON", D2D_RECT_F { left: rx + 18.0, top: 192.0, right: rx + 254.0, bottom: 218.0 }, 11.0, DWRITE_FONT_WEIGHT_SEMI_BOLD, rgba(255, 255, 255, 1.0), DWRITE_TEXT_ALIGNMENT_CENTER, true)?;

            // Client config snippet box
            self.fill_round_rect(rt, rx, 242.0, rw, 126.0, 10.0, pal.canvas, Some((pal.border, 1.0)))?;
            let snippet = "{ \"mcpServers\": { \"voiceinput\": {\n    \"command\": \"%LOCALAPPDATA%\\\\VoiceInput\\\\voiceinput-mcp.exe\",\n    \"args\": []\n} } }";
            self.draw_text(rt, snippet, D2D_RECT_F { left: rx + 16.0, top: 254.0, right: rx + rw - 16.0, bottom: 358.0 }, 12.0, DWRITE_FONT_WEIGHT_REGULAR, pal.accent_green, DWRITE_TEXT_ALIGNMENT_LEADING, false)?;

            // Privacy-redacted diagnostics card
            self.fill_round_rect(rt, rx, 384.0, rw, 134.0, 12.0, pal.surface_elevated, Some((pal.border, 1.0)))?;
            self.draw_text(rt, "0 字节明文脱敏诊断包（.zip）", D2D_RECT_F { left: rx + 18.0, top: 396.0, right: rx + rw - 18.0, bottom: 422.0 }, 14.0, DWRITE_FONT_WEIGHT_BOLD, pal.text_primary, DWRITE_TEXT_ALIGNMENT_LEADING, true)?;
            self.draw_text(rt, "日志自动按日滚动（5 MB 上限，保留 7 天），所有 rawText / finalText / clipboard / prompt 字段均强制脱敏为 <redacted:len=N>，导出包绝不包含任何音频与转写原文。", D2D_RECT_F { left: rx + 18.0, top: 426.0, right: rx + rw - 18.0, bottom: 468.0 }, 11.5, DWRITE_FONT_WEIGHT_REGULAR, pal.text_secondary, DWRITE_TEXT_ALIGNMENT_LEADING, false)?;
            self.fill_round_rect(rt, rx + 18.0, 476.0, 184.0, 30.0, 8.0, pal.accent_green, None)?;
            self.draw_text(rt, "导出脱敏诊断包 (.zip)", D2D_RECT_F { left: rx + 18.0, top: 476.0, right: rx + 202.0, bottom: 506.0 }, 12.0, DWRITE_FONT_WEIGHT_BOLD, rgba(255, 255, 255, 1.0), DWRITE_TEXT_ALIGNMENT_CENTER, true)?;
            Ok(())
        })?;
        generated.push(p5.to_string_lossy().to_string());

        Ok(generated)
    }
}

pub fn render_screenshots_headless(out_dir: &Path) -> Result<Vec<String>, String> {
    unsafe {
        let hr = CoInitializeEx(None, COINIT_APARTMENTTHREADED);
        let should_uninit = hr.is_ok();
        let res = D2DRenderer::new()
            .and_then(|r| r.export_all_mvp_screenshots(out_dir))
            .map_err(|e| format!("Direct2D/WIC screenshot rendering failed: {:?}", e));
        if should_uninit {
            CoUninitialize();
        }
        res
    }
}
