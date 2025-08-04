package main

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg" // We need this for the pre-compression step
	_ "image/png"
	"log"
	"syscall/js"

	webp "github.com/HugoSmits86/nativewebp"
	pigo "github.com/esimov/pigo/core"
)

var (
	pigoClassifier *pigo.Pigo
)

func main() {
	fmt.Println("Go WASM Initialized (Pigo)")
	js.Global().Set("loadClassifier", js.FuncOf(loadClassifier))
	js.Global().Set("detectAndCrop", js.FuncOf(detectAndCrop))
	js.Global().Call("onGoWasmReady")
	<-make(chan bool)
}

func loadClassifier(this js.Value, args []js.Value) interface{} {
	classifierDataJS := args[0]
	classifierBytes := make([]byte, classifierDataJS.Get("length").Int())
	js.CopyBytesToGo(classifierBytes, classifierDataJS)

	p := pigo.NewPigo()
	var err error
	pigoClassifier, err = p.Unpack(classifierBytes)
	if err != nil {
		log.Printf("Error unpacking classifier: %v", err)
		return nil
	}
	log.Println("Pigo classifier loaded successfully!")
	return nil
}

func detectAndCrop(this js.Value, args []js.Value) interface{} {
	if pigoClassifier == nil {
		log.Println("Error: pigo classifier is not loaded.")
		return js.Null()
	}

	imgBytesJS := args[0]
	imgBytes := make([]byte, imgBytesJS.Get("length").Int())
	js.CopyBytesToGo(imgBytes, imgBytesJS)

	img, _, err := image.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		log.Printf("Error decoding image: %v", err)
		return js.Null()
	}

	pixels := pigo.RgbToGrayscale(img)
	cols, rows := img.Bounds().Dx(), img.Bounds().Dy()

	cParams := pigo.CascadeParams{
		MinSize:     20,
		MaxSize:     1000,
		ShiftFactor: 0.1,
		ScaleFactor: 1.05,
		ImageParams: pigo.ImageParams{
			Pixels: pixels,
			Rows:   rows,
			Cols:   cols,
			Dim:    cols,
		},
	}

	dets := pigoClassifier.RunCascade(cParams, 0.0)
	dets = pigoClassifier.ClusterDetections(dets, 0.2)

	if len(dets) == 0 {
		log.Println("Pigo: No face detected.")
		return js.Null()
	}

	face := dets[0]
	cropRect := image.Rect(

		face.Col-face.Scale/2,
		face.Row-face.Scale/2,
		face.Col+face.Scale/2,
		face.Row+face.Scale/2,
	)

	croppedImg := img.(interface {
		SubImage(r image.Rectangle) image.Image
	}).SubImage(cropRect)

	// --- NEW TWO-STEP COMPRESSION ---

	// 1. First, compress the cropped image to a low-quality JPEG in memory.
	var jpegBuffer bytes.Buffer
	jpegOptions := &jpeg.Options{Quality: 50} // Set quality to 50%
	if err := jpeg.Encode(&jpegBuffer, croppedImg, jpegOptions); err != nil {
		log.Printf("Error during JPEG pre-compression: %v", err)
		return js.Null()
	}

	// 2. Decode that low-quality JPEG back into an image object.
	lowQualityImg, _, err := image.Decode(&jpegBuffer)
	if err != nil {
		log.Printf("Error decoding intermediate JPEG: %v", err)
		return js.Null()
	}

	// 3. Now, do the final lossless WebP compression on the lower-quality image.
	var webpBuffer bytes.Buffer
	if err := webp.Encode(&webpBuffer, lowQualityImg, nil); err != nil {
		log.Printf("Error encoding to WebP: %v", err)
		return js.Null()
	}

	// --- END OF NEW COMPRESSION ---

	webpBytes := webpBuffer.Bytes()
	jsResultArray := js.Global().Get("Uint8Array").New(len(webpBytes))
	js.CopyBytesToJS(jsResultArray, webpBytes)

	return jsResultArray
}
