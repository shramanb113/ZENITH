#include "textflag.h"

// Y0-Y3 hold the 16 float64 lanes; see dot.go for the order of addition.

// MULADD adds the product of two 4 x float32 operands to the lanes in acc.
#define MULADD(x, y, acc) \
	VCVTPS2PD x, Y6      \
	VCVTPS2PD y, Y7      \
	VMULPD    Y7, Y6, Y6 \
	VADDPD    Y6, acc, acc

#define ZERO              \
	VXORPD Y0, Y0, Y0 \
	VXORPD Y1, Y1, Y1 \
	VXORPD Y2, Y2, Y2 \
	VXORPD Y3, Y3, Y3

// REDUCE leaves the sum of the lanes in X0, as blockSum does.
#define REDUCE                     \
	VADDPD       Y1, Y0, Y0    \
	VADDPD       Y3, Y2, Y2    \
	VADDPD       Y2, Y0, Y0    \
	VEXTRACTF128 $1, Y0, X1    \
	VADDPD       X1, X0, X0    \
	VUNPCKHPD    X0, X0, X1    \
	VADDSD       X1, X0, X0

// func cpuid1ECX() uint32
TEXT ·cpuid1ECX(SB), NOSPLIT, $0-4
	MOVL $1, AX
	XORL CX, CX
	CPUID
	MOVL CX, ret+0(FP)
	RET

// func dotF32F16SIMD(q *float32, v *uint16, n int) float64
TEXT ·dotF32F16SIMD(SB), NOSPLIT, $0-32
	MOVQ q+0(FP), SI
	MOVQ v+8(FP), DI
	MOVQ n+16(FP), CX
	ZERO

loop:
	VCVTPH2PS    (DI), Y4
	VCVTPH2PS    16(DI), Y5
	MULADD((SI), X4, Y0)
	VEXTRACTF128 $1, Y4, X4
	MULADD(16(SI), X4, Y1)
	MULADD(32(SI), X5, Y2)
	VEXTRACTF128 $1, Y5, X5
	MULADD(48(SI), X5, Y3)
	ADDQ         $64, SI
	ADDQ         $32, DI
	SUBQ         $16, CX
	JNZ          loop

	REDUCE
	VMOVSD X0, ret+24(FP)
	VZEROUPPER
	RET

// func dotF16F16SIMD(a, b *uint16, n int) float64
TEXT ·dotF16F16SIMD(SB), NOSPLIT, $0-32
	MOVQ a+0(FP), SI
	MOVQ b+8(FP), DI
	MOVQ n+16(FP), CX
	ZERO

loop:
	VCVTPH2PS    (SI), Y8
	VCVTPH2PS    16(SI), Y9
	VCVTPH2PS    (DI), Y4
	VCVTPH2PS    16(DI), Y5
	MULADD(X8, X4, Y0)
	VEXTRACTF128 $1, Y8, X8
	VEXTRACTF128 $1, Y4, X4
	MULADD(X8, X4, Y1)
	MULADD(X9, X5, Y2)
	VEXTRACTF128 $1, Y9, X9
	VEXTRACTF128 $1, Y5, X5
	MULADD(X9, X5, Y3)
	ADDQ         $32, SI
	ADDQ         $32, DI
	SUBQ         $16, CX
	JNZ          loop

	REDUCE
	VMOVSD X0, ret+24(FP)
	VZEROUPPER
	RET
