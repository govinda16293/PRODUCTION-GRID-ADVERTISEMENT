// Made-up data from api/cmd/demoseed, and the click model that ml/train.py learned from it.
const DATA = {
 "views": 23130,
 "clicks": 1161,
 "free": 102,
 "spent": 966900,
 "owners": 676316,
 "days": [
  [
   1,
   55620
  ],
  [
   2,
   54592
  ],
  [
   3,
   59453
  ],
  [
   4,
   53999
  ],
  [
   5,
   72499
  ],
  [
   6,
   74457
  ],
  [
   7,
   65810
  ],
  [
   8,
   66730
  ],
  [
   9,
   81260
  ],
  [
   10,
   65167
  ],
  [
   11,
   81714
  ],
  [
   12,
   73243
  ],
  [
   13,
   77703
  ],
  [
   14,
   84653
  ]
 ],
 "ads": [
  [
   "Chai Baksa",
   11906,
   768,
   501869
  ],
  [
   "Gully Kicks",
   654,
   20,
   28795
  ],
  [
   "Khel Ghar",
   3860,
   182,
   206795
  ],
  [
   "Mitti Diya",
   2227,
   88,
   71051
  ],
  [
   "Pustak Adda",
   894,
   50,
   29821
  ],
  [
   "Safar Bags",
   3589,
   53,
   128569
  ]
 ],
 "lift": [
  {
   "shop": "Chai Baksa",
   "shown": 11383,
   "shownBought": 645,
   "held": 2938,
   "heldBought": 79,
   "spent": 479536
  },
  {
   "shop": "Safar Bags",
   "shown": 2941,
   "shownBought": 69,
   "held": 705,
   "heldBought": 16,
   "spent": 105685
  }
 ],
 "adverts": [
  {
   "id": "bdb9aede-0521-52b3-be3d-e72a4b56372c",
   "shop": "Chai Baksa",
   "title": "Assam chai, first box ₹99",
   "body": "Fresh from the garden. Free delivery on your first order.",
   "bid": 900,
   "include": [],
   "exclude": [],
   "reward": "Free masala tin with your first box",
   "code": "",
   "cap": 3
  },
  {
   "id": "1d0f9ac9-2063-5548-8a30-5247c61916ec",
   "shop": "Gully Kicks",
   "title": "Sneakers under ₹1,999",
   "body": "New drops every Friday. Easy size exchange.",
   "bid": 1600,
   "include": [],
   "exclude": [
    "[?&]cat=(kitchen|garden)(&|$)"
   ],
   "reward": "",
   "code": "",
   "cap": 3
  },
  {
   "id": "64d8ab52-0dab-5fc2-8ba8-bdfba36b936e",
   "shop": "Khel Ghar",
   "title": "Cricket bats from ₹1,499",
   "body": "English and Kashmir willow, knocked in and ready to play.",
   "bid": 1400,
   "include": [
    "[?&]cat=(sports|books|mobile)(&|$)"
   ],
   "exclude": [],
   "reward": "₹150 off any bat",
   "code": "BALLA150",
   "cap": 3
  },
  {
   "id": "9afa4770-34d8-53ab-8ef8-f6e3dde965f7",
   "shop": "Mitti Diya",
   "title": "Hand-poured candles, ₹249",
   "body": "Made by a women's collective in Jaipur.",
   "bid": 1000,
   "include": [
    "[?&]cat=(garden|kitchen|fashion)(&|$)"
   ],
   "exclude": [],
   "reward": "",
   "code": "",
   "cap": 3
  },
  {
   "id": "60f39dc2-bdea-58e0-be1f-5223978b94b2",
   "shop": "Pustak Adda",
   "title": "Buy 2 books, get 1 free",
   "body": "Hindi, English and Punjabi titles, sent the same day.",
   "bid": 700,
   "include": [],
   "exclude": [],
   "reward": "",
   "code": "",
   "cap": 3
  },
  {
   "id": "c9b715d9-fb09-5017-be3d-8a66c65712bb",
   "shop": "Safar Bags",
   "title": "Cabin bags with a 5 year warranty",
   "body": "Light, tough and made to fit the overhead bin.",
   "bid": 3000,
   "include": [
    "[?&]amount=\\d{4,}"
   ],
   "exclude": [],
   "reward": "",
   "code": "",
   "cap": 3
  }
 ],
 "websites": [
  {
   "slot": "15a1de3e-2087-589a-a615-ca262a4b2c5e",
   "name": "Harit Plants",
   "domain": "harit-plants.example",
   "block": [
    "chai"
   ],
   "cat": "garden",
   "item": "Areca palm, 2 feet",
   "amount": 549
  },
  {
   "slot": "126daeb0-7ce7-58e0-8e82-803cefb57b95",
   "name": "Phone Wala",
   "domain": "phone-wala.example",
   "block": [
    "phones?|mobiles?"
   ],
   "cat": "mobile",
   "item": "Tempered glass and case",
   "amount": 649
  },
  {
   "slot": "e8ca7a1e-2017-5e63-987e-8dba23f86688",
   "name": "Rasoi Steel",
   "domain": "rasoi-steel.example",
   "block": [
    "warranty"
   ],
   "cat": "kitchen",
   "item": "Pressure cooker, 5 litre",
   "amount": 2150
  },
  {
   "slot": "1f22723c-e0d6-562d-904c-5e2b48960f2e",
   "name": "Suti Kurta",
   "domain": "suti-kurta.example",
   "block": [
    "sneakers?|kurtas?"
   ],
   "cat": "fashion",
   "item": "Indigo cotton kurta",
   "amount": 1299
  }
 ]
};
const MODEL = {"version":1,"intercept":-2.01803,"weights":{"campaign=1d0f9ac9-2063-5548-8a30-5247c61916ec":-0.55544,"campaign=60f39dc2-bdea-58e0-be1f-5223978b94b2":0.11879,"campaign=64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":-0.1154,"campaign=9afa4770-34d8-53ab-8ef8-f6e3dde965f7":-0.25962,"campaign=bdb9aede-0521-52b3-be3d-e72a4b56372c":0.27679,"campaign=c9b715d9-fb09-5017-be3d-8a66c65712bb":-1.21044,"device=desktop":-1.51081,"device=mobile":-0.23451,"hour=0":0.16424,"hour=1":-0.19133,"hour=10":-0.23031,"hour=11":0.01815,"hour=12":0.10092,"hour=13":-0.3002,"hour=14":-0.15615,"hour=15":-0.24284,"hour=16":-0.10366,"hour=17":-0.16151,"hour=18":-0.26473,"hour=19":0.00116,"hour=2":0.08601,"hour=20":0.09715,"hour=21":-0.09157,"hour=22":0.11248,"hour=23":-0.09907,"hour=3":-0.15569,"hour=4":-0.42629,"hour=5":-0.10421,"hour=6":0.03954,"hour=7":0.3388,"hour=8":0.08813,"hour=9":-0.26436,"slot=126daeb0-7ce7-58e0-8e82-803cefb57b95":-0.40004,"slot=15a1de3e-2087-589a-a615-ca262a4b2c5e":-0.36611,"slot=1f22723c-e0d6-562d-904c-5e2b48960f2e":-0.58651,"slot=e8ca7a1e-2017-5e63-987e-8dba23f86688":-0.39267}};
if (typeof module !== "undefined") module.exports = { DATA, MODEL };
