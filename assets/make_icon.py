"""Draws assets/everglow.ico. Needs Pillow and the DejaVu fonts."""
from PIL import Image, ImageDraw, ImageFont

FONT = "/usr/share/fonts/truetype/dejavu/DejaVuSerif-Bold.ttf"
S = 1024

def render(size):
    small = size <= 32  # fewer details and bigger letters stay legible
    grad = Image.new("RGBA", (S, S))
    d = ImageDraw.Draw(grad)
    stops = [(232, 141, 108), (217, 115, 82), (170, 78, 50)]  # main color: #d97352
    for y in range(S):
        t = y / (S - 1) * 2
        a, b = stops[:2] if t <= 1 else stops[1:]
        u = t if t <= 1 else t - 1
        d.line([(0, y), (S, y)], fill=tuple(int(p + (q - p) * u) for p, q in zip(a, b)) + (255,))
    mask = Image.new("L", (S, S), 0)
    ImageDraw.Draw(mask).rounded_rectangle([0, 0, S - 1, S - 1], radius=200, fill=255)
    img = Image.new("RGBA", (S, S))
    img.paste(grad, mask=mask)
    d = ImageDraw.Draw(img)
    if not small:
        d.rounded_rectangle([44, 44, S - 45, S - 45], radius=164, outline=(255, 255, 255, 255), width=28)
    target = S * (0.86 if small else 0.72)
    font = ImageFont.truetype(FONT, 500)
    l, t, r, b = font.getbbox("EG")
    font = ImageFont.truetype(FONT, int(500 * target / (r - l)))
    l, t, r, b = font.getbbox("EG")
    d.text(((S - (r - l)) / 2 - l, (S - (b - t)) / 2 - t), "EG", font=font, fill=(255, 255, 255, 255))
    return img.resize((size, size), Image.LANCZOS)

sizes = [16, 24, 32, 48, 64, 128, 256]
images = [render(n) for n in sizes]
images[-1].save("assets/everglow.ico", sizes=[(n, n) for n in sizes], append_images=images[:-1])
render(256).save("/tmp/preview.png")
sheet = Image.new("RGBA", (460, 280), (240, 240, 240, 255))
x = 10
for n in (256, 64, 48, 32, 16):
    im = render(n)
    if n == 256: sheet.alpha_composite(im, (10, 12)); x = 280
    else: sheet.alpha_composite(im, (x, 100)); x += n + 8
sheet.save("/tmp/sheet.png")
