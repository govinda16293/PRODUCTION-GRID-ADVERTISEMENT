// Made-up data from api/cmd/demoseed, and the click model that ml/train.py learned from it.
const DATA = {
 "views": 22855,
 "clicks": 1214,
 "free": 125,
 "spent": 1068487,
 "owners": 747401,
 "days": [
  [
   1,
   63159
  ],
  [
   2,
   73275
  ],
  [
   3,
   59196
  ],
  [
   4,
   74113
  ],
  [
   5,
   70101
  ],
  [
   6,
   56789
  ],
  [
   7,
   80402
  ],
  [
   8,
   82321
  ],
  [
   9,
   88950
  ],
  [
   10,
   75418
  ],
  [
   11,
   79405
  ],
  [
   12,
   95118
  ],
  [
   13,
   83729
  ],
  [
   14,
   86511
  ]
 ],
 "ads": [
  [
   "Chai Baksa",
   11823,
   744,
   474543
  ],
  [
   "Gully Kicks",
   624,
   25,
   34813
  ],
  [
   "Khel Ghar",
   3768,
   226,
   254650
  ],
  [
   "Mitti Diya",
   2223,
   96,
   77543
  ],
  [
   "Pustak Adda",
   951,
   40,
   24216
  ],
  [
   "Safar Bags",
   3466,
   83,
   202722
  ]
 ],
 "lift": [
  {
   "shop": "Chai Baksa",
   "shown": 3354,
   "shownBought": 181,
   "held": 867,
   "heldBought": 29,
   "spent": 473801
  },
  {
   "shop": "Safar Bags",
   "shown": 1941,
   "shownBought": 58,
   "held": 495,
   "heldBought": 13,
   "spent": 187447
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
   "block": [],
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
const MODEL = {"version":2,"intercept":-3.43184,"weights":{"bought=126daeb0-7ce7-58e0-8e82-803cefb57b95>1d0f9ac9-2063-5548-8a30-5247c61916ec":0.22262,"bought=126daeb0-7ce7-58e0-8e82-803cefb57b95>60f39dc2-bdea-58e0-be1f-5223978b94b2":0.04246,"bought=126daeb0-7ce7-58e0-8e82-803cefb57b95>64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":0.4341,"bought=126daeb0-7ce7-58e0-8e82-803cefb57b95>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":-0.30851,"bought=126daeb0-7ce7-58e0-8e82-803cefb57b95>bdb9aede-0521-52b3-be3d-e72a4b56372c":-0.19811,"bought=126daeb0-7ce7-58e0-8e82-803cefb57b95>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.10726,"bought=15a1de3e-2087-589a-a615-ca262a4b2c5e>1d0f9ac9-2063-5548-8a30-5247c61916ec":-0.20817,"bought=15a1de3e-2087-589a-a615-ca262a4b2c5e>60f39dc2-bdea-58e0-be1f-5223978b94b2":0.18769,"bought=15a1de3e-2087-589a-a615-ca262a4b2c5e>64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":-0.50954,"bought=15a1de3e-2087-589a-a615-ca262a4b2c5e>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":0.31577,"bought=15a1de3e-2087-589a-a615-ca262a4b2c5e>bdb9aede-0521-52b3-be3d-e72a4b56372c":0.19728,"bought=15a1de3e-2087-589a-a615-ca262a4b2c5e>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.16798,"bought=1f22723c-e0d6-562d-904c-5e2b48960f2e>1d0f9ac9-2063-5548-8a30-5247c61916ec":-0.24685,"bought=1f22723c-e0d6-562d-904c-5e2b48960f2e>60f39dc2-bdea-58e0-be1f-5223978b94b2":-0.18513,"bought=1f22723c-e0d6-562d-904c-5e2b48960f2e>64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":-0.30496,"bought=1f22723c-e0d6-562d-904c-5e2b48960f2e>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":-0.04765,"bought=1f22723c-e0d6-562d-904c-5e2b48960f2e>bdb9aede-0521-52b3-be3d-e72a4b56372c":-0.06247,"bought=1f22723c-e0d6-562d-904c-5e2b48960f2e>c9b715d9-fb09-5017-be3d-8a66c65712bb":0.24273,"bought=e8ca7a1e-2017-5e63-987e-8dba23f86688>1d0f9ac9-2063-5548-8a30-5247c61916ec":-0.37478,"bought=e8ca7a1e-2017-5e63-987e-8dba23f86688>60f39dc2-bdea-58e0-be1f-5223978b94b2":-0.06591,"bought=e8ca7a1e-2017-5e63-987e-8dba23f86688>64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":-0.26205,"bought=e8ca7a1e-2017-5e63-987e-8dba23f86688>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":0.12056,"bought=e8ca7a1e-2017-5e63-987e-8dba23f86688>bdb9aede-0521-52b3-be3d-e72a4b56372c":0.07433,"bought=e8ca7a1e-2017-5e63-987e-8dba23f86688>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.07961,"campaign=1d0f9ac9-2063-5548-8a30-5247c61916ec":-0.02379,"campaign=60f39dc2-bdea-58e0-be1f-5223978b94b2":-0.00231,"campaign=64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":0.14282,"campaign=9afa4770-34d8-53ab-8ef8-f6e3dde965f7":-0.09979,"campaign=bdb9aede-0521-52b3-be3d-e72a4b56372c":0.2819,"campaign=c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.44373,"clicked=64d8ab52-0dab-5fc2-8ba8-bdfba36b936e>1d0f9ac9-2063-5548-8a30-5247c61916ec":0.10265,"clicked=64d8ab52-0dab-5fc2-8ba8-bdfba36b936e>64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":-0.07712,"clicked=64d8ab52-0dab-5fc2-8ba8-bdfba36b936e>bdb9aede-0521-52b3-be3d-e72a4b56372c":0.07048,"clicked=64d8ab52-0dab-5fc2-8ba8-bdfba36b936e>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.10649,"clicked=9afa4770-34d8-53ab-8ef8-f6e3dde965f7>60f39dc2-bdea-58e0-be1f-5223978b94b2":0.00807,"clicked=9afa4770-34d8-53ab-8ef8-f6e3dde965f7>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":0.19998,"clicked=9afa4770-34d8-53ab-8ef8-f6e3dde965f7>bdb9aede-0521-52b3-be3d-e72a4b56372c":0.00928,"clicked=9afa4770-34d8-53ab-8ef8-f6e3dde965f7>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.09612,"clicked=bdb9aede-0521-52b3-be3d-e72a4b56372c>1d0f9ac9-2063-5548-8a30-5247c61916ec":-0.09783,"clicked=bdb9aede-0521-52b3-be3d-e72a4b56372c>60f39dc2-bdea-58e0-be1f-5223978b94b2":0.1272,"clicked=bdb9aede-0521-52b3-be3d-e72a4b56372c>64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":0.03177,"clicked=bdb9aede-0521-52b3-be3d-e72a4b56372c>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":-0.05054,"clicked=bdb9aede-0521-52b3-be3d-e72a4b56372c>bdb9aede-0521-52b3-be3d-e72a4b56372c":0.19306,"clicked=bdb9aede-0521-52b3-be3d-e72a4b56372c>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.14328,"clicked=c9b715d9-fb09-5017-be3d-8a66c65712bb>bdb9aede-0521-52b3-be3d-e72a4b56372c":-0.1947,"clicked=c9b715d9-fb09-5017-be3d-8a66c65712bb>c9b715d9-fb09-5017-be3d-8a66c65712bb":0.16156,"device=desktop":-0.67939,"device=mobile":0.53448,"here=126daeb0-7ce7-58e0-8e82-803cefb57b95>1d0f9ac9-2063-5548-8a30-5247c61916ec":-0.02379,"here=126daeb0-7ce7-58e0-8e82-803cefb57b95>60f39dc2-bdea-58e0-be1f-5223978b94b2":0.0565,"here=126daeb0-7ce7-58e0-8e82-803cefb57b95>64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":0.14282,"here=126daeb0-7ce7-58e0-8e82-803cefb57b95>bdb9aede-0521-52b3-be3d-e72a4b56372c":-0.12166,"here=126daeb0-7ce7-58e0-8e82-803cefb57b95>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.10258,"here=15a1de3e-2087-589a-a615-ca262a4b2c5e>60f39dc2-bdea-58e0-be1f-5223978b94b2":0.18738,"here=15a1de3e-2087-589a-a615-ca262a4b2c5e>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":-0.01592,"here=15a1de3e-2087-589a-a615-ca262a4b2c5e>bdb9aede-0521-52b3-be3d-e72a4b56372c":0.24424,"here=15a1de3e-2087-589a-a615-ca262a4b2c5e>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.49768,"here=1f22723c-e0d6-562d-904c-5e2b48960f2e>60f39dc2-bdea-58e0-be1f-5223978b94b2":-0.0646,"here=1f22723c-e0d6-562d-904c-5e2b48960f2e>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":-0.18926,"here=1f22723c-e0d6-562d-904c-5e2b48960f2e>bdb9aede-0521-52b3-be3d-e72a4b56372c":-0.03407,"here=1f22723c-e0d6-562d-904c-5e2b48960f2e>c9b715d9-fb09-5017-be3d-8a66c65712bb":0.15653,"here=e8ca7a1e-2017-5e63-987e-8dba23f86688>60f39dc2-bdea-58e0-be1f-5223978b94b2":-0.18159,"here=e8ca7a1e-2017-5e63-987e-8dba23f86688>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":0.10539,"here=e8ca7a1e-2017-5e63-987e-8dba23f86688>bdb9aede-0521-52b3-be3d-e72a4b56372c":0.19339,"hour=0":-0.12248,"hour=1":0.03515,"hour=10":0.00667,"hour=11":-0.10917,"hour=12":0.05386,"hour=13":0.0458,"hour=14":-0.24664,"hour=15":-0.0571,"hour=16":-0.10993,"hour=17":0.06734,"hour=18":0.08659,"hour=19":0.12539,"hour=2":-0.36174,"hour=20":0.01807,"hour=21":0.34257,"hour=22":0.04237,"hour=23":-0.12056,"hour=3":-0.15397,"hour=4":0.09539,"hour=5":0.21181,"hour=6":-0.13536,"hour=7":0.01659,"hour=8":0.07676,"hour=9":0.04771,"passed=1d0f9ac9-2063-5548-8a30-5247c61916ec":0.07864,"passed=60f39dc2-bdea-58e0-be1f-5223978b94b2":-0.3081,"passed=64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":-0.00756,"passed=9afa4770-34d8-53ab-8ef8-f6e3dde965f7":-0.02186,"passed=bdb9aede-0521-52b3-be3d-e72a4b56372c":0.00626,"passed=c9b715d9-fb09-5017-be3d-8a66c65712bb":0.0123,"slot=126daeb0-7ce7-58e0-8e82-803cefb57b95":-0.04871,"slot=15a1de3e-2087-589a-a615-ca262a4b2c5e":-0.08198,"slot=1f22723c-e0d6-562d-904c-5e2b48960f2e":-0.1314,"slot=e8ca7a1e-2017-5e63-987e-8dba23f86688":0.11719}};
if (typeof module !== "undefined") module.exports = { DATA, MODEL };
