package modelspec

// checksums holds the SHA-256 of every file the registry downloads. Each URL
// names a fixed repository revision, so the bytes cannot change under a
// released version. To move a model to a newer revision, change its URL and the
// hash here together (the publisher shows it at
// https://huggingface.co/api/models/<repo>/tree/<revision>).
var checksums = map[string]string{
	"https://huggingface.co/Snowflake/snowflake-arctic-embed-s/resolve/e596f507467533e48a2e17c007f0e1dacc837b33/onnx/model_int8.onnx":
		"f93ff225320628d2e88baf2a395cae791b0e3b27edf5c70bf7b312a4d3260c14",
	"https://huggingface.co/Xenova/LaBSE/resolve/147002d501fc76ecd313c631999ea796520fea74/onnx/model_quantized.onnx":
		"2d209704455c8e5718dbef9c46ca22c823eb35256b74b4122d90845310c7ef82",
	"https://huggingface.co/Xenova/LaBSE/resolve/147002d501fc76ecd313c631999ea796520fea74/vocab.txt":
		"7453247caa2cf23116c1da332bec0cc1c9ef896b7803591a62ad2007b7a33c33",
	"https://huggingface.co/Xenova/all-MiniLM-L6-v2/resolve/751bff37182d3f1213fa05d7196b954e230abad9/onnx/model_quantized.onnx":
		"afdb6f1a0e45b715d0bb9b11772f032c399babd23bfc31fed1c170afc848bdb1",
	"https://huggingface.co/Xenova/bge-base-en-v1.5/resolve/4d6cd88e18e51a5e020c2c305726d76ada9c03cf/onnx/model_quantized.onnx":
		"c9729cc84cbd0e9fecc759505d2be65916c9fe05222d7ea26c65fcb3382af38d",
	"https://huggingface.co/Xenova/bge-small-en-v1.5/resolve/ea104dacec62c0de699686887e3f920caeb4f3e3/onnx/model_quantized.onnx":
		"6c9c6101a956d62dfb5e7190c538226c0c5bb9cb27b651234b6df063ee7dbfe4",
	"https://huggingface.co/Xenova/clip-vit-base-patch32/resolve/6b7c523703ae26e39be4b03774966f8571c7f523/merges.txt":
		"9fd691f7c8039210e0fced15865466c65820d09b63988b0174bfe25de299051a",
	"https://huggingface.co/Xenova/clip-vit-base-patch32/resolve/6b7c523703ae26e39be4b03774966f8571c7f523/onnx/text_model_quantized.onnx":
		"73baab855d406190da9faa498cfedf65f15cf309f4cc7385b7b032e6d08e5c3a",
	"https://huggingface.co/Xenova/clip-vit-base-patch32/resolve/6b7c523703ae26e39be4b03774966f8571c7f523/onnx/vision_model_quantized.onnx":
		"583fd1110a514667812fee7d684952aaf82a99b959760c8d7dca7e0ab9839299",
	"https://huggingface.co/Xenova/clip-vit-base-patch32/resolve/6b7c523703ae26e39be4b03774966f8571c7f523/vocab.json":
		"5047b556ce86ccaf6aa22b3ffccfc52d391ea4accdab9c2f2407da5b742d4363",
	"https://huggingface.co/Xenova/distiluse-base-multilingual-cased-v2/resolve/cad454171d918d9873a2701ba245054b6c1760dd/onnx/model_quantized.onnx":
		"1724c10ba3b33b58afb6ce73bbf3e0528921bd4d4e1bf5a569b6d73f234e72bf",
	"https://huggingface.co/Xenova/distiluse-base-multilingual-cased-v2/resolve/cad454171d918d9873a2701ba245054b6c1760dd/vocab.txt":
		"fe0fda7c425b48c516fc8f160d594c8022a0808447475c1a7c6d6479763f310c",
	"https://huggingface.co/Xenova/e5-base-v2/resolve/21f8d0e36fdfe76e6a023802dfb293fc6d750ad1/onnx/model_quantized.onnx":
		"d0a7aadf8227f5212695488d99de54523678f5f9ecfb070f2b58cc76cd84d882",
	"https://huggingface.co/Xenova/gte-base/resolve/ffdeea73386c8c0f73931ebed6878aa715eca7d3/onnx/model_quantized.onnx":
		"699c5233f2ed9e7230af2d0cb7a50d364fa40d0f72f8312cad74d86a38676637",
	"https://huggingface.co/Xenova/gte-small/resolve/5927d1727bb12db490052a1b33265ad78058de08/onnx/model_quantized.onnx":
		"18dec105109b6004369799ca4761fb8fb413c64172c02147bcfac186b5c5f6cb",
	"https://huggingface.co/Xenova/ms-marco-MiniLM-L-12-v2/resolve/42a4a787e30451cf9dbd09080c2a5b8dde332c1e/onnx/model_int8.onnx":
		"4509e8d29fce1db0ecdf9413c4269ccd7787fc925ecd2bdd3fd2fe99bc9b6b6f",
	"https://huggingface.co/Xenova/ms-marco-MiniLM-L-6-v2/resolve/a09144355adeed5f58c8ed011d209bf8ee5a1fec/onnx/model_quantized.onnx":
		"e9d8ebf845c413e981c175bfe49a3bfa9b3dcce2a3ba54875ee5df5a58639fbe",
	"https://huggingface.co/Xenova/ms-marco-TinyBERT-L-2-v2/resolve/b76bb5e1fefd66aa36cd108622d768e86c015ff1/onnx/model_int8.onnx":
		"f24d6dcf08df3d26b8fba3886942575b64856deba7ac2aa0962c2fb2ccd6d895",
	"https://huggingface.co/mixedbread-ai/mxbai-embed-xsmall-v1/resolve/e6ac24e5d6efb8782b59de1647b3ececb4ece94e/onnx/model_int8.onnx":
		"952f996d8cf46c311ee8654a750fa942b71c8b94aabe69d043dbb2bcaff5528e",
	"https://huggingface.co/sentence-transformers/LaBSE/resolve/836121a0533e5664b21c7aacc5d22951f2b8b25b/2_Dense/model.safetensors":
		"f866c945fa2147ce4940c8ead0b4b20af4217e0f4664bd35f41c2a0967c4fe77",
	"https://huggingface.co/sentence-transformers/distiluse-base-multilingual-cased-v2/resolve/bfe45d0732ca50787611c0fe107ba278c7f3f889/2_Dense/model.safetensors":
		"0a21b1ce908e772ebf09f93c20ca09524c32706e9918d9c0169a3f0663b191ed",
}

// SHA256 is the pinned hash of the file at url, or "" for a URL the registry
// does not list.
func SHA256(url string) string { return checksums[url] }
