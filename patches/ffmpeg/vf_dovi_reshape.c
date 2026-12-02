/*
 * vf_dovi_reshape.c
 *
 * Dolby Vision P5/P8 CPU reshaping filter.
 *
 * Applies the per-frame RPU metadata (AV_FRAME_DATA_DOVI_METADATA side data
 * from hevc decoder) to perform:
 *
 *   1. Per-component piecewise reshaping (polynomial or MMR)
 *   2. ycc_to_rgb matrix (with offset)
 *   3. PQ EOTF → linear light
 *   4. rgb_to_lms matrix
 *   5. PQ encode → LMS domain
 *   6. HPE LMS→RGB → linear BT.2020 RGB
 *
 * Output: GBRP10LE (linear BT.2020, full range).
 * Downstream: zscale or tonemap filter for BT.2020→BT.709 + PQ→SDR.
 *
 * Algorithm reference: libplacebo src/shaders/colorspace.c (pl_shader_dovi_reshape)
 * Data structures: libavutil/dovi_meta.h
 *
 * Copyright (c) 2026 PT-Forward project
 * Based on libplacebo's implementation (LGPL v2.1+)
 */

#include "libavutil/dovi_meta.h"
#include "filters.h"
#include "formats.h"
#include "video.h"
#include <float.h>
#include <math.h>
#include <string.h>

typedef struct DoviReshapeContext {
    const AVClass *class;
    /* per-frame cached state */
    int has_metadata;
    double bl_scale;  /* 2^(-bl_bit_depth) */
    double coef_scale; /* 2^(-coefficient_log2_denom) */
} DoviReshapeContext;

/* ============ PQ constants (BT.2100 Table 5) ============ */
#define PQ_M1 (2610.0 / 4096.0 / 4.0)
#define PQ_M2 (2523.0 / 4096.0 * 128.0)
#define PQ_C1 (3424.0 / 4096.0)
#define PQ_C2 (2413.0 / 4096.0 * 32.0)
#define PQ_C3 (2392.0 / 4096.0 * 32.0)

static inline double pq_eotf(double e)
{
    /* PQ inverse EOTF: code value [0,1] → linear light [0,1] (normalized 10000 nit) */
    double ep = pow(e, 1.0 / PQ_M2);
    double num = fmax(ep - PQ_C1, 0.0);
    double den = fmax(PQ_C2 - PQ_C3 * ep, DBL_EPSILON);
    double y = pow(num / den, 1.0 / PQ_M1);
    return y;
}

static inline double pq_eotf_inv(double y)
{
    /* PQ OETF: linear light [0,1] → code value [0,1] */
    double yp = pow(y, PQ_M1);
    double num = (PQ_C1 + PQ_C2 * yp);
    double den = (1.0 + PQ_C3 * yp);
    double e = pow(num / den, PQ_M2);
    return e;
}

/* ============ HPE (Hunt-Pointer-Estevez) LMS→RGB for BT.2020 ============ */
/* libplacebo uses the composite (HPE_inv × rgb_to_lms) applied in PQ domain.
 * However, the standard approach for our pipeline is:
 * After rgb_to_lms_matrix in linear domain, use HPE to go back to RGB.
 * For BT.2020 without crosstalk, we use the standard HPE matrix.
 */
static const double hpe_lms_to_rgb[3][3] = {
    {  2.858, -1.094, -0.373 },
    { -1.060,  2.062, -0.081 },
    {  0.027, -0.546,  1.578 },
};

/* ============ Piecewise reshape for one component ============ */
static inline double reshape_one_comp(
    const AVDOVIReshapingCurve *curve,
    int comp,           /* 0=Y, 1=Cb, 2=Cr — but this is the component being reshaped */
    double s0, double s1, double s2,  /* all three input components (for MMR) */
    double pivot_scale, /* converts code value to [0,1] */
    double coef_scale   /* 2^(-log2_denom) */
)
{
    /* Find the piece that s0 falls into (pivot binary search) */
    int piece = -1;
    uint16_t code = (uint16_t)(s0 * pivot_scale);

    for (int i = 0; i < curve->num_pivots - 1; i++) {
        if (code >= curve->pivots[i] && code < curve->pivots[i + 1]) {
            piece = i;
            break;
        }
    }
    if (piece < 0) {
        /* Clamp to last piece */
        piece = curve->num_pivots - 2;
        if (code < curve->pivots[0]) piece = 0;
    }

    switch (curve->mapping_idc[piece]) {
    case AV_DOVI_MAPPING_POLYNOMIAL: {
        double c0 = (double)curve->poly_coef[piece][0] * coef_scale;
        double c1 = (double)curve->poly_coef[piece][1] * coef_scale;
        double c2 = (double)curve->poly_coef[piece][2] * coef_scale;
        double s = s0;  /* normalized [0,1] */
        /* output = (c2·s + c1)·s + c0 */
        return (c2 * s + c1) * s + c0;
    }
    case AV_DOVI_MAPPING_MMR: {
        int order = curve->mmr_order[piece];
        double result = (double)curve->mmr_constant[piece] * coef_scale;

        /* signal vectors */
        double sig[3]  = { s0, s1, s2 };
        double sigX[4] = { s0 * s1, s0 * s2, s1 * s2, s0 * s1 * s2 };

        for (int ord = 1; ord <= order; ord++) {
            const int64_t *coefs = curve->mmr_coef[piece][ord - 1];
            /* dot(coefs[0..2], sig^ord) */
            for (int k = 0; k < 3; k++) {
                double sig_p = pow(sig[k], (double)ord);
                result += (double)coefs[k] * coef_scale * sig_p;
            }
            /* dot(coefs[3..6], sigX^ord) */
            for (int k = 0; k < 4; k++) {
                double sigx_p = pow(sigX[k], (double)ord);
                result += (double)coefs[3 + k] * coef_scale * sigx_p;
            }
        }
        return result;
    }
    default:
        /* Fallback: identity */
        return s0;
    }
}

/* ============ Filter ============ */
static av_cold int init(AVFilterContext *ctx)
{
    DoviReshapeContext *s = ctx->priv;
    s->has_metadata = 0;
    return 0;
}

static int query_formats(const AVFilterContext *ctx,
                         AVFilterFormatsConfig **cfg_in,
                         AVFilterFormatsConfig **cfg_out)
{
    int ret;
    AVFilterFormats *in_formats = NULL;
    AVFilterFormats *out_formats = NULL;

    /* Input: yuv420p10le (P5/P8 BL typical) */
    if ((ret = ff_add_format(&in_formats, AV_PIX_FMT_YUV420P10LE)) < 0)
        return ret;
    if ((ret = ff_formats_ref(in_formats, &cfg_in[0]->formats)) < 0)
        return ret;

    /* Output: gbrp10le (linear BT.2020 RGB) */
    if ((ret = ff_add_format(&out_formats, AV_PIX_FMT_GBRP10LE)) < 0)
        return ret;
    if ((ret = ff_formats_ref(out_formats, &cfg_out[0]->formats)) < 0)
        return ret;

    return 0;
}

static int filter_frame(AVFilterLink *inlink, AVFrame *in)
{
    AVFilterContext *ctx = inlink->dst;
    AVFilterLink *outlink = ctx->outputs[0];
    AVFrame *out;
    const AVDOVIMetadata *dovi = NULL;
    AVFrameSideData *sd;

    /* Get DOVI metadata from frame side data */
    sd = av_frame_get_side_data(in, AV_FRAME_DATA_DOVI_METADATA);
    if (!sd) {
        /* No DOVI metadata: pass through unchanged */
        av_log(ctx, AV_LOG_WARNING, "No DOVI metadata in frame — passing through.\n");
        return ff_filter_frame(outlink, in);
    }

    dovi = (const AVDOVIMetadata *)sd->data;

    /* Get the sub-structures via offsets */
    const AVDOVIRpuDataHeader *hdr =
        (const AVDOVIRpuDataHeader *)((const uint8_t *)dovi + dovi->header_offset);
    const AVDOVIDataMapping *mapping =
        (const AVDOVIDataMapping *)((const uint8_t *)dovi + dovi->mapping_offset);
    const AVDOVIColorMetadata *color =
        (const AVDOVIColorMetadata *)((const uint8_t *)dovi + dovi->color_offset);

    int bl_bit_depth = hdr->bl_bit_depth;
    double bl_scale = 1.0 / (double)(1 << bl_bit_depth);
    double coef_scale = 1.0 / (double)(1 << hdr->coef_log2_denom);

    /* Check NLQ (Profile 7 FEL) — we only support BL-only (P5/P8 MEL) */
    if (mapping->nlq_method_idc != AV_DOVI_NLQ_NONE && mapping->nlq[0].vdr_in_max != 0) {
        av_log(ctx, AV_LOG_WARNING,
               "DoVi FEL (NLQ) detected — residual not composed, BL only. "
               "Results may be approximate.\n");
    }

    /* Allocate output frame */
    out = ff_get_video_buffer(outlink, outlink->w, outlink->h);
    if (!out) {
        av_frame_free(&in);
        return AVERROR(ENOMEM);
    }
    av_frame_copy_props(out, in);

    const int w = in->width;
    const int h = in->height;

    /* Input planes */
    const uint16_t *src_y  = (const uint16_t *)in->data[0];
    const uint16_t *src_cb = (const uint16_t *)in->data[1];
    const uint16_t *src_cr = (const uint16_t *)in->data[2];
    const int src_y_stride  = in->linesize[0] / 2;
    const int src_cb_stride = in->linesize[1] / 2;
    const int src_cr_stride = in->linesize[2] / 2;

    /* Output planes (GBRP: R=data[0], G=data[1], B=data[2]) */
    uint16_t *dst_r = (uint16_t *)out->data[2]; /* GBRP: data[0]=G, [1]=B, [2]=R */
    uint16_t *dst_g = (uint16_t *)out->data[0];
    uint16_t *dst_b = (uint16_t *)out->data[1];
    const int dst_stride = out->linesize[0] / 2;

    /* Extract color matrix (rational → double) */
    double ycc2rgb[3][3];
    double ycc_off[3];
    double rgb2lms[3][3];
    for (int i = 0; i < 3; i++) {
        for (int j = 0; j < 3; j++) {
            ycc2rgb[i][j] = av_q2d(color->ycc_to_rgb_matrix[i * 3 + j]);
            rgb2lms[i][j] = av_q2d(color->rgb_to_lms_matrix[i * 3 + j]);
        }
        ycc_off[i] = av_q2d(color->ycc_to_rgb_offset[i]);
    }

    /* PQ LUT for 10-bit input (performance) */
    /* We'll compute per-pixel without LUT for correctness first */
    (void)pq_eotf_inv; /* mark used to silence warning */

    /* Process frame */
    for (int y = 0; y < h; y++) {
        const uint16_t *py  = src_y + y * src_y_stride;
        const uint16_t *pcb = src_cb + (y >> 1) * src_cb_stride;
        const uint16_t *pcr = src_cr + (y >> 1) * src_cr_stride;
        uint16_t *pr = dst_r + y * dst_stride;
        uint16_t *pg = dst_g + y * dst_stride;
        uint16_t *pb = dst_b + y * dst_stride;

        for (int x = 0; x < w; x++) {
            double yc = (double)py[x] * bl_scale;   /* [0,1] */
            double cb = (double)pcb[x >> 1] * bl_scale;
            double cr = (double)pcr[x >> 1] * bl_scale;

            /* Step 1: Per-component reshaping */
            double ry = reshape_one_comp(&mapping->curves[0], 0, yc, cb, cr,
                                          (double)(1 << bl_bit_depth), coef_scale);
            double rcb = reshape_one_comp(&mapping->curves[1], 1, cb, yc, cr,
                                           (double)(1 << bl_bit_depth), coef_scale);
            double rcr = reshape_one_comp(&mapping->curves[2], 2, cr, yc, cb,
                                           (double)(1 << bl_bit_depth), coef_scale);

            /* Clamp reshaped values to [0, 2^signal_bit_depth] */
            double sig_max = (double)(1 << color->signal_bit_depth) * bl_scale;
            ry  = av_clipd(ry, 0.0, sig_max);
            rcb = av_clipd(rcb, 0.0, sig_max);
            rcr = av_clipd(rcr, 0.0, sig_max);

            /* Step 2: ycc_to_rgb with offset */
            double rgb_pq[3];
            for (int i = 0; i < 3; i++) {
                double m00 = ycc2rgb[i][0], m01 = ycc2rgb[i][1], m02 = ycc2rgb[i][2];
                rgb_pq[i] = m00 * (ry - ycc_off[0]) + m01 * (rcb - ycc_off[1]) + m02 * (rcr - ycc_off[2]);
            }

            /* Step 4+5: PQ EOTF → linear → rgb_to_lms → HPE→RGB → PQ OETF
             * libplacebo 链：EOTF 后用 composite (HPE_inv × rgb_to_lms)
             * 然后 OETF encode 回 PQ domain——输出 BT.2020/PQ 让 zscale
             * 正确做 PQ→SDR tone mapping */
            double rgb_lin[3];
            for (int i = 0; i < 3; i++)
                rgb_lin[i] = pq_eotf(av_clipd(rgb_pq[i], 0.0, 1.0));

            /* composite: rgb_to_lms → HPE→RGB（等价于 HPE_inv × rgb_to_lms） */
            double lms_lin[3];
            for (int i = 0; i < 3; i++) {
                lms_lin[i] = rgb2lms[i][0] * rgb_lin[0] + rgb2lms[i][1] * rgb_lin[1] + rgb2lms[i][2] * rgb_lin[2];
            }
            double out_lin[3];
            for (int i = 0; i < 3; i++) {
                out_lin[i] = hpe_lms_to_rgb[i][0] * lms_lin[0] +
                             hpe_lms_to_rgb[i][1] * lms_lin[1] +
                             hpe_lms_to_rgb[i][2] * lms_lin[2];
            }

            /* Step 6: PQ OETF → back to PQ encoded BT.2020 RGB */
            double out_pq[3];
            for (int i = 0; i < 3; i++)
                out_pq[i] = pq_eotf_inv(av_clipd(out_lin[i], 0.0, 1.0));

            /* Output: GBRP10 — data[0]=G, data[1]=B, data[2]=R（FFmpeg plane 序）
             * out_pq[0]=R, [1]=G, [2]=B（色彩矩阵行主序·行=RGB）——写入须对齐 */
            pr[x] = (uint16_t)av_clip_uintp2(lrint(out_pq[0] * 1023.0), 10); /* R plane(data[2]) ← R */
            pg[x] = (uint16_t)av_clip_uintp2(lrint(out_pq[1] * 1023.0), 10); /* G plane(data[0]) ← G */
            pb[x] = (uint16_t)av_clip_uintp2(lrint(out_pq[2] * 1023.0), 10); /* B plane(data[1]) ← B */
        }
    }

    /* Set output color metadata: BT.2020/PQ RGB (PQ encoded, NOT linear) */
    out->colorspace = AVCOL_SPC_RGB;
    out->color_primaries = AVCOL_PRI_BT2020;
    out->color_trc = AVCOL_TRC_SMPTE2084; /* PQ — zscale 做 PQ→SDR tone map */
    out->color_range = AVCOL_RANGE_JPEG; /* full range */

    /* Strip DOVI side data from output (no longer relevant) */
    av_frame_remove_side_data(out, AV_FRAME_DATA_DOVI_RPU_BUFFER);
    av_frame_remove_side_data(out, AV_FRAME_DATA_DOVI_METADATA);

    av_frame_free(&in);
    return ff_filter_frame(outlink, out);
}

/* ============ Filter registration ============ */

static const AVFilterPad dovi_reshape_inputs[] = {
    {
        .name = "default",
        .type = AVMEDIA_TYPE_VIDEO,
        .filter_frame = filter_frame,
    },
};

static const AVFilterPad dovi_reshape_outputs[] = {
    {
        .name = "default",
        .type = AVMEDIA_TYPE_VIDEO,
    },
};

const FFFilter ff_vf_dovi_reshape = {
    .p.name        = "dovi_reshape",
    .p.description = "Apply Dolby Vision RPU reshaping (CPU, P5/P8 BL-only)",
    .priv_size     = sizeof(DoviReshapeContext),
    .p.flags       = AVFILTER_FLAG_SUPPORT_TIMELINE_GENERIC,
    .init          = init,
    FILTER_INPUTS(dovi_reshape_inputs),
    FILTER_OUTPUTS(dovi_reshape_outputs),
    FILTER_QUERY_FUNC2(query_formats),
};
