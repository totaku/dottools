package main

/*
#cgo LDFLAGS: -framework CoreFoundation -framework CoreGraphics -framework ImageIO
#include <CoreFoundation/CoreFoundation.h>
#include <CoreGraphics/CoreGraphics.h>
#include <ImageIO/ImageIO.h>

// ImageIO supplies the macOS codecs, including WebP, and applies EXIF rotation.
static CGImageRef openPage(const UInt8 *p, size_t n) {
    CFDataRef data = CFDataCreate(NULL, p, n);
    if (!data) return NULL;
    CGImageSourceRef src = CGImageSourceCreateWithData(data, NULL);
    CFRelease(data);
    if (!src) return NULL;
    CGImageRef img = NULL;
    if (CGImageSourceGetCount(src) == 1) {
        const void *keys[] = {kCGImageSourceCreateThumbnailFromImageAlways,
                              kCGImageSourceCreateThumbnailWithTransform};
        const void *values[] = {kCFBooleanTrue, kCFBooleanTrue};
        CFDictionaryRef opts = CFDictionaryCreate(NULL, keys, values, 2, NULL, NULL);
        img = CGImageSourceCreateThumbnailAtIndex(src, 0, opts);
        CFRelease(opts);
    }
    CFRelease(src);
    return img;
}

static int renderPage(CGImageRef img, UInt8 *pixels, int x, int y, int w, int h,
                      int outW, int outH, int gray) {
    CGImageRef part = CGImageCreateWithImageInRect(img, CGRectMake(x,y,w,h));
    if (!part) return 0;
    CGColorSpaceRef space = gray ? CGColorSpaceCreateDeviceGray() : CGColorSpaceCreateDeviceRGB();
    CGContextRef ctx = CGBitmapContextCreate(pixels,outW,outH,8,outW*(gray?1:4),space,
        gray ? kCGImageAlphaNone : kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
    CGColorSpaceRelease(space);
    if (ctx) {
        CGRect box = CGRectMake(0,0,outW,outH);
        if (gray) {
            CGContextSetGrayFillColor(ctx,1,1);
            CGContextFillRect(ctx,box);
        }
        CGContextSetInterpolationQuality(ctx,kCGInterpolationHigh);
        CGContextDrawImage(ctx,box,part);
        CGContextRelease(ctx);
    }
    CGImageRelease(part);
    return ctx != NULL;
}
*/
import "C"

import (
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"math"
)

type options struct {
	output                             string
	optimize, split, crop, dedupe, dry bool
}

type volume struct {
	options
	seen                                map[[32]byte]string
	total, duplicates, spreads, cropped int
	input                               int64
}

// Ignore near-white paper, leave a narrow safety margin around the artwork.
func inkBounds(img *image.RGBA, box image.Rectangle) image.Rectangle {
	left, top, right, bottom := box.Max.X, box.Max.Y, box.Min.X, box.Min.Y
	for y := box.Min.Y; y < box.Max.Y; y++ {
		row := img.Pix[y*img.Stride:]
		for x := box.Min.X; x < box.Max.X; x++ {
			p := row[4*x : 4*x+4]
			if int(p[3])-int(min(p[0], p[1], p[2])) > 8 {
				left = min(left, x)
				top = min(top, y)
				right = max(right, x+1)
				bottom = max(bottom, y+1)
			}
		}
	}
	if left >= right {
		return box
	}
	return image.Rect(left, top, right, bottom).Inset(-4).Intersect(box)
}

func (v *volume) transform(data []byte, ext string, emit func(string, func(io.Writer) error) error) error {
	if len(data) == 0 {
		return fmt.Errorf("пустая страница")
	}
	img := C.openPage((*C.UInt8)(&data[0]), C.size_t(len(data)))
	if img == 0 {
		return fmt.Errorf("не удалось открыть изображение в ImageIO, проверьте формат и число кадров")
	}
	defer C.CGImageRelease(img)
	w, h := int(C.CGImageGetWidth(img)), int(C.CGImageGetHeight(img))
	if w <= 0 || h <= 0 || w > 100000000/h {
		return fmt.Errorf("недопустимый размер страницы %d × %d", w, h)
	}
	full := image.Rect(0, 0, w, h)
	boxes := []image.Rectangle{full}
	if v.split && w > h {
		boxes = []image.Rectangle{image.Rect(w/2, 0, w, h), image.Rect(0, 0, w/2, h)}
		v.spreads++
	}
	render := func(pix []byte, b image.Rectangle, d image.Rectangle, gray int) error {
		if C.renderPage(img, (*C.UInt8)(&pix[0]), C.int(b.Min.X), C.int(b.Min.Y), C.int(b.Dx()), C.int(b.Dy()), C.int(d.Dx()), C.int(d.Dy()), C.int(gray)) == 0 {
			return fmt.Errorf("не удалось обработать страницу")
		}
		return nil
	}
	var color *image.RGBA
	if v.crop || (!v.optimize && len(boxes) > 1) {
		color = image.NewRGBA(full)
		if err := render(color.Pix, full, full, 0); err != nil {
			return err
		}
	}
	for _, b := range boxes {
		if v.crop {
			cropped := inkBounds(color, b)
			if cropped != b {
				v.cropped++
			}
			b = cropped
		}
		var err error
		switch {
		case v.optimize:
			scale := min(1.0, 1404/float64(b.Dx()), 1872/float64(b.Dy()))
			dst := image.NewGray(image.Rect(0, 0, max(1, int(math.Round(float64(b.Dx())*scale))), max(1, int(math.Round(float64(b.Dy())*scale)))))
			if err = render(dst.Pix, b, dst.Bounds(), 1); err != nil {
				return err
			}
			if ext == ".jpg" || ext == ".jpeg" {
				err = emit(".jpg", func(w io.Writer) error { return jpeg.Encode(w, dst, &jpeg.Options{Quality: 95}) })
			} else {
				err = emit(".png", func(w io.Writer) error { return png.Encode(w, dst) })
			}
		case b == full:
			err = emit(ext, func(w io.Writer) error { _, e := w.Write(data); return e })
		default:
			err = emit(".png", func(w io.Writer) error { return png.Encode(w, color.SubImage(b)) })
		}
		if err != nil {
			return err
		}
	}
	return nil
}
