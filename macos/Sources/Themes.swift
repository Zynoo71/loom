extension Theme {
    /// Light is one ink on paper. Dark keeps the data in warm champagne gold on a sunset ground, warm at the top
    /// and cooling down the window; the wells, lines, and secondary text are translucent light laid over it.
    static let loom = Theme(
        name: "Loom",
        light: Palette(
            groundTop: 0xf6f6f7, groundBottom: 0xf6f6f7, page: 0xffffff, well: 0xf1f1f3, card: 0xffffff, tile: 0xebebee, control: 0xffffff,
            hover: Hex(0x17171a, 0.045), press: Hex(0x17171a, 0.085),
            line: Hex(0x17171a, 0.11), faintLine: Hex(0x17171a, 0.065), edge: Hex(0x17171a, 0.17),
            fg: 0x17171a, onFg: 0xffffff, fgSecondary: Hex(0x17171a, 0.74), muted: Hex(0x17171a, 0.54), faint: Hex(0x17171a, 0.34),
            tint: 0x17171a, data: 0x17171a, dataSecondary: Hex(0x17171a, 0.34), dataSoft: Hex(0x17171a, 0.08), blank: Hex(0x17171a, 0.05),
            ok: 0x16804a, okSoft: Hex(0x16804a, 0.11), bad: 0xc92a2a, badSoft: Hex(0xc92a2a, 0.10), warn: 0xb45309, warnSoft: Hex(0xb45309, 0.11),
            codeHeader: Hex(0xf1f1f3, 0.5), codeCanvas: 0xfbfbfb,
            codeKeyword: 0xcf222e, codeSymbol: 0x8250df, codeParameter: 0x0550ae, codeString: 0x0a3069, codeComment: 0x6e7781
        ),
        dark: Palette(
            groundTop: 0x523d33, groundBottom: 0x3a4c55, page: Hex(0x262626, 0.22), well: Hex(0xffffff, 0.05), card: 0x262626, tile: Hex(0xffffff, 0.08), control: Hex(0xffffff, 0.07),
            hover: Hex(0xffffff, 0.05), press: Hex(0xffffff, 0.08),
            line: Hex(0xffffff, 0.08), faintLine: Hex(0xffffff, 0.05), edge: Hex(0xffffff, 0.1),
            fg: 0xf4f1ed, onFg: 0x141618, fgSecondary: Hex(0xffffff, 0.74), muted: Hex(0xffffff, 0.52), faint: Hex(0xffffff, 0.34),
            tint: 0x7c7c80, data: 0xdfb070, dataSecondary: Hex(0xdfb070, 0.32), dataSoft: Hex(0xdfb070, 0.16), blank: Hex(0xffffff, 0.06),
            ok: 0x5fd394, okSoft: Hex(0x5fd394, 0.14), bad: 0xf2837a, badSoft: Hex(0xf2837a, 0.16), warn: 0xf2cf52, warnSoft: Hex(0xf2cf52, 0.14),
            codeHeader: Hex(0x000000, 0.16), codeCanvas: Hex(0x000000, 0.24),
            codeKeyword: 0xff7b72, codeSymbol: 0xd2a8ff, codeParameter: 0x79c0ff, codeString: 0xa5d6ff, codeComment: 0x8b949e
        )
    )
}
