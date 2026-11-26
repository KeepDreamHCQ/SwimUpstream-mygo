ObjC.import("AppKit");
ObjC.import("Vision");
ObjC.import("PDFKit");

function recognize(handler) {
  const request = $.VNRecognizeTextRequest.alloc.init;
  request.recognitionLevel = 0; // VNRequestTextRecognitionLevelAccurate
  request.recognitionLanguages = $(["zh-Hans", "en-US"]);
  request.usesLanguageCorrection = false;
  if (handler.isNil() || !handler.performRequestsError($.NSArray.arrayWithObject(request), Ref())) {
    throw new Error("Vision recognition failed");
  }

  const words = [];
  const observations = request.results;
  for (let i = 0; i < Number(observations.count); i++) {
    const observation = observations.objectAtIndex(i);
    const candidate = observation.topCandidates(1).firstObject;
    if (candidate.isNil()) continue;
    const text = ObjC.unwrap(candidate.string);
    const confidence = Number(candidate.confidence);
    for (const token of text.matchAll(/\S+/g)) {
      let box = observation.boundingBox;
      if (token[0] !== text) {
        const region = candidate.boundingBoxForRangeError($.NSMakeRange(token.index, token[0].length), Ref());
        if (region.isNil()) continue;
        box = region.boundingBox;
      }
      words.push({
        text: token[0], confidence: confidence,
        x: box.origin.x, y: 1 - box.origin.y - box.size.height,
        w: box.size.width, h: box.size.height,
      });
    }
  }
  return words;
}

function run(args) {
  const url = $.NSURL.fileURLWithPath(args[1]);
  const options = $.NSDictionary.dictionary;
  if (args[0] !== ".pdf") {
    return JSON.stringify([recognize($.VNImageRequestHandler.alloc.initWithURLOptions(url, options))]);
  }

  const document = $.PDFDocument.alloc.initWithURL(url);
  if (document.isNil() || document.isLocked || !Number(document.pageCount)) {
    throw new Error("Could not open PDF");
  }
  const pages = [];
  for (let i = 0; i < Number(document.pageCount); i++) {
    const page = document.pageAtIndex(i);
    const thumbnail = page.thumbnailOfSizeForBox($.NSMakeSize(3000, 3000), 1); // Crop box.
    const image = thumbnail.CGImageForProposedRectContextHints(null, $.NSGraphicsContext.currentContext, options);
    pages.push(recognize($.VNImageRequestHandler.alloc.initWithCGImageOptions(image, options)));
  }
  return JSON.stringify(pages);
}
